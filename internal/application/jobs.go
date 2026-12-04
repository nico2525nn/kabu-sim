package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/portfolio"
	"kabu-sim/internal/domain/rules"
	"kabu-sim/internal/domain/trading"
)

type MaintenanceReport struct {
	At              time.Time `json:"at"`
	AccountsChecked int       `json:"accountsChecked"`
	CallsIssued     int       `json:"callsIssued"`
	CallsCleared    int       `json:"callsCleared"`
	Forced          int       `json:"forcedLiquidations"`
	Expired         int       `json:"expiredOrders"`
	Activated       int       `json:"activatedOrders"`
	Errors          []string  `json:"errors"`
}

// RunMaintenance is invoked by the in-process scheduler. It is intentionally
// idempotent: repeated runs do not duplicate calls, notifications or fills.
func (s *Service) RunMaintenance(ctx context.Context) MaintenanceReport {
	rep := MaintenanceReport{At: s.now()}
	accounts, err := s.Store.AllAccounts(ctx)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return rep
	}
	for _, a := range accounts {
		rep.AccountsChecked++
		accrued, err := s.Store.AccrueMarginPositionsChanged(ctx, a.ID, s.now())
		if err != nil {
			rep.Errors = append(rep.Errors, "accrue "+a.ID+": "+err.Error())
		}
		issued, cleared, forced, err := s.checkMargin(ctx, a)
		rep.CallsIssued += issued
		rep.CallsCleared += cleared
		rep.Forced += forced
		if err != nil {
			rep.Errors = append(rep.Errors, "margin "+a.ID+": "+err.Error())
		}
		exp, act, err := s.maintainOrders(ctx, a)
		rep.Expired += exp
		rep.Activated += act
		if err != nil {
			rep.Errors = append(rep.Errors, "orders "+a.ID+": "+err.Error())
		}
		if accrued || issued+cleared+forced > 0 {
			s.PublishUser(a.UserID, "account.updated", map[string]any{"accountId": a.ID})
		}
	}
	return rep
}

type marginAssessment struct {
	has         bool
	emergency   bool
	worst       decimal.Decimal
	worstMarket rules.Market
	profiles    map[rules.Market]rules.RuleSet
}

func hasUSDMarginPosition(positions []storage.MarginPosition) bool {
	for _, p := range positions {
		if p.Currency == money.USD {
			return true
		}
	}
	return false
}

// assessMargin is the single maintenance/emergency boundary used by both the
// periodic call check and the pre-mutation forced-sale gate.
func (s *Service) assessMargin(positions []storage.MarginPosition, qs map[string]storage.Quote, fx decimal.Decimal) (marginAssessment, error) {
	groups := map[rules.Market]*struct {
		legs    []portfolio.MarginLeg
		profile rules.RuleSet
	}{}
	for _, p := range positions {
		q, ok := qs[p.InstrumentID]
		if !ok || !q.Price.IsPositive() {
			return marginAssessment{}, fmt.Errorf("missing price for %s; margin call evaluation skipped", p.Symbol)
		}
		rate := decimal.NewFromInt(1)
		if p.Currency == money.USD {
			if !fx.IsPositive() {
				return marginAssessment{}, fmt.Errorf("USD/JPY quote is not available")
			}
			rate = fx
		}
		g := groups[p.Market]
		if g == nil {
			profile, perr := s.ruleFor(p.RuleVersion)
			if perr != nil {
				profile = s.Rules
			}
			g = &struct {
				legs    []portfolio.MarginLeg
				profile rules.RuleSet
			}{profile: profile}
			groups[p.Market] = g
		}
		g.legs = append(g.legs, portfolio.MarginLeg{Side: p.Side, Quantity: p.Quantity, EntryPrice: p.EntryPrice, CurrentPrice: q.Price,
			FX: rate, DepositJPY: p.DepositJPY, AccruedFeesJPY: p.AccruedInterestJPY.Add(p.AccruedBorrowJPY), Market: string(p.Market)})
	}
	out := marginAssessment{profiles: map[rules.Market]rules.RuleSet{}}
	for mk, g := range groups {
		out.profiles[mk] = g.profile
		sum := portfolio.MarginValue(g.legs)
		terms := g.profile.ByMarket(mk).Margin
		if sum.MaintenanceRatio.LessThan(terms.MaintenanceRate) {
			if !out.has || sum.MaintenanceRatio.LessThan(out.worst) {
				out.worst, out.worstMarket, out.has = sum.MaintenanceRatio, mk, true
			}
			if sum.MaintenanceRatio.LessThan(terms.EmergencyRate) {
				out.emergency = true
			}
		}
	}
	return out, nil
}

func (s *Service) checkMargin(ctx context.Context, acc storage.Account) (issued, cleared, forced int, err error) {
	positions, err := s.Store.MarginPositions(ctx, acc.ID, false)
	if err != nil {
		return 0, 0, 0, err
	}
	state, err := s.Store.MarginState(ctx, acc.ID)
	if err != nil {
		return 0, 0, 0, err
	}
	if len(positions) == 0 {
		if state.CallStatus == "CALL" {
			_ = s.Store.ClearMarginCall(ctx, acc.ID)
			return 0, 1, 0, nil
		}
		if eq, _, e := s.Store.Equity(ctx, acc.ID); e == nil && !eq.IsNegative() {
			_ = s.Store.SetNegativeEquity(ctx, acc.ID, decimal.Zero)
		}
		return 0, 0, 0, nil
	}
	if state.CallStatus == "CALL" && strings.HasPrefix(state.CallReason, "FORCED_PENDING") {
		n, ferr := s.forceLiquidate(ctx, acc, "FORCED")
		return issued, cleared, n, ferr
	}
	ids := []string{}
	for _, p := range positions {
		ids = append(ids, p.InstrumentID)
	}
	qs, err := s.Store.Quotes(ctx, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	fx := decimal.NewFromInt(1)
	if hasUSDMarginPosition(positions) {
		fx, err = s.fxRate(ctx)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	assessment, aerr := s.assessMargin(positions, qs, fx)
	if aerr != nil {
		return 0, 0, 0, aerr
	}
	if !assessment.has {
		if state.CallStatus == "CALL" {
			_ = s.Store.ClearMarginCall(ctx, acc.ID)
			cleared++
		}
		return issued, cleared, forced, nil
	}
	if assessment.emergency {
		n, ferr := s.forceLiquidate(ctx, acc, "EMERGENCY")
		return issued, cleared, n, ferr
	}
	if state.CallStatus != "CALL" || state.CallDeadline == nil {
		profile := assessment.profiles[assessment.worstMarket]
		deadline, derr := profile.AddBusinessDays(assessment.worstMarket, s.now(), profile.ByMarket(assessment.worstMarket).Margin.CallBusinessDays)
		if derr != nil {
			return issued, cleared, forced, derr
		}
		if err := s.Store.AddMarginCall(ctx, acc.ID, fmt.Sprintf("maintenance %.2f%% < %.2f%%", assessment.worst.Mul(decimal.NewFromInt(100)).InexactFloat64(), profile.ByMarket(assessment.worstMarket).Margin.MaintenanceRate.Mul(decimal.NewFromInt(100)).InexactFloat64()), string(assessment.worstMarket), deadline); err != nil {
			return issued, cleared, forced, err
		}
		ub := ""
		_ = s.Store.Tx(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT user_id FROM accounts WHERE id=?`, acc.ID).Scan(&ub)
		})
		if ub != "" {
			s.Store.CreateNotificationDedup(ctx, ub, "MARGIN_CALL", "追証", "維持率が基準を下回りました。期限までに資金追加または返済してください。",
				map[string]any{"accountId": acc.ID, "deadline": deadline.Format(time.RFC3339), "ratio": assessment.worst.StringFixed(4),
					"reason": "MARGIN_MAINTENANCE"}, "margin:"+acc.ID+":"+deadline.Format("2006-01-02"))
			s.PublishUser(ub, "margin.call", map[string]any{"accountId": acc.ID, "deadline": deadline.Format(time.RFC3339)})
		}
		issued++
		return issued, cleared, forced, nil
	}
	if state.CallDeadline != nil && !state.CallDeadline.After(s.now()) {
		n, ferr := s.forceLiquidate(ctx, acc, "DEADLINE")
		return issued, cleared, n, ferr
	}
	return issued, cleared, forced, nil
}

func (s *Service) topUpMargin(ctx context.Context, acc storage.Account, market rules.Market, required decimal.Decimal, maxAmount decimal.Decimal, positions []storage.MarginPosition, qs map[string]storage.Quote) (decimal.Decimal, error) {
	if !required.IsPositive() {
		return decimal.Zero, nil
	}
	available, err := s.Store.AvailableCash(ctx, acc.ID, money.JPY)
	if err != nil {
		return decimal.Zero, err
	}
	if !available.IsPositive() {
		return decimal.Zero, nil
	}
	allocate := decimal.Min(decimal.Min(required, available), maxAmount)
	if !allocate.IsPositive() {
		return decimal.Zero, nil
	}
	fx, _ := s.fxRate(ctx)
	weights := []struct {
		p storage.MarginPosition
		w decimal.Decimal
	}{}
	totalWeight := decimal.Zero
	for _, p := range positions {
		if p.Market != market || p.Status != "OPEN" {
			continue
		}
		q, ok := qs[p.InstrumentID]
		if !ok {
			continue
		}
		rate := decimal.NewFromInt(1)
		if p.Currency == money.USD {
			rate = fx
		}
		w := q.Price.Mul(p.Quantity).Mul(rate)
		weights = append(weights, struct {
			p storage.MarginPosition
			w decimal.Decimal
		}{p, w})
		totalWeight = totalWeight.Add(w)
	}
	if !totalWeight.IsPositive() {
		return decimal.Zero, nil
	}
	remaining := allocate
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		for i, item := range weights {
			part := allocate.Mul(item.w).Div(totalWeight).Round(0)
			if i == len(weights)-1 {
				part = remaining
			}
			part = decimal.Min(part, remaining)
			if part.IsZero() {
				continue
			}
			p, perr := s.Store.MarginPositionTx(ctx, tx, item.p.ID)
			if perr != nil {
				return perr
			}
			p.DepositJPY = p.DepositJPY.Add(part)
			if p.TransferCount > 0 {
				// New collateral is new funding for a transferred position, not
				// investment performance.
				p.TransferredValueJPY = p.TransferredValueJPY.Add(part)
			}
			if perr := s.Store.UpdateMarginPositionTx(ctx, tx, p); perr != nil {
				return perr
			}
			if perr := s.Store.AddCashTx(ctx, tx, acc.ID, money.JPY, part.Neg(), "MARGIN_COLLATERAL", p.ID); perr != nil {
				return perr
			}
			seq, seqErr := s.Store.NextAuditSeqTx(ctx, tx)
			if seqErr != nil {
				return seqErr
			}
			if _, perr := tx.ExecContext(ctx, `INSERT INTO margin_collateral_events(id,position_id,account_id,amount_jpy,ref_id,operation_seq,event_at) VALUES(?,?,?,?,?,?,?)`,
				storage.NewID("mce"), p.ID, acc.ID, part.String(), "margin_collateral", seq, s.now().Format(time.RFC3339Nano)); perr != nil {
				return perr
			}
			remaining = remaining.Sub(part)
		}
		return nil
	})
	if err != nil {
		return decimal.Zero, err
	}
	return allocate.Sub(remaining), nil
}

// topUpFromDeposit allocates only the freshly deposited amount to margin
// collateral. Pre-existing free cash is not silently converted by a call
// check; the user sees an explicit deposit/top-up.
func (s *Service) topUpFromDeposit(ctx context.Context, acc storage.Account, depositJPY decimal.Decimal) error {
	positions, err := s.Store.MarginPositions(ctx, acc.ID, false)
	if err != nil || len(positions) == 0 {
		return err
	}
	ids := []string{}
	for _, p := range positions {
		ids = append(ids, p.InstrumentID)
	}
	qs, _ := s.Store.Quotes(ctx, ids)
	fx, _ := s.fxRate(ctx)
	budget := depositJPY
	for _, mk := range []rules.Market{rules.JP, rules.US} {
		var legs []portfolio.MarginLeg
		for _, p := range positions {
			if p.Market != mk {
				continue
			}
			q, ok := qs[p.InstrumentID]
			if !ok {
				continue
			}
			rate := decimal.NewFromInt(1)
			if p.Currency == money.USD {
				rate = fx
			}
			legs = append(legs, portfolio.MarginLeg{Side: p.Side, Quantity: p.Quantity, EntryPrice: p.EntryPrice, CurrentPrice: q.Price, FX: rate, DepositJPY: p.DepositJPY, AccruedFeesJPY: p.AccruedInterestJPY.Add(p.AccruedBorrowJPY), Market: string(p.Market)})
		}
		if len(legs) == 0 {
			continue
		}
		sum := portfolio.MarginValue(legs)
		profile := s.Rules
		for _, p := range positions {
			if p.Market == mk && p.RuleVersion != "" {
				if pf, perr := s.ruleFor(p.RuleVersion); perr == nil {
					profile = pf
				}
				break
			}
		}
		terms := profile.ByMarket(mk).Margin
		if sum.MaintenanceRatio.LessThan(terms.MaintenanceRate) {
			required := terms.MaintenanceRate.Mul(sum.GrossExposureJPY).Sub(sum.EquityJPY)
			allocated, aerr := s.topUpMargin(ctx, acc, mk, required, budget, positions, qs)
			if aerr != nil {
				return aerr
			}
			budget = budget.Sub(allocated)
			if !budget.IsPositive() {
				break
			}
		}
	}
	return nil
}

func (s *Service) forceLiquidate(ctx context.Context, acc storage.Account, reason string) (int, error) {
	var liquidated []storage.MarginPosition
	var deferred []string
	err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
		freshAcc, err := s.Store.AccountOwnedTx(ctx, tx, acc.UserID, acc.ID)
		if err != nil {
			return err
		}
		valid, _, err := s.forceRiskStillValidTx(ctx, tx, freshAcc.ID, reason)
		if err != nil {
			return err
		}
		if !valid {
			// The call/deadline or emergency reason was resolved after the
			// periodic check read its snapshot. Do not mutate orders or fills.
			return nil
		}
		positions, err := s.Store.MarginPositionsTx(ctx, tx, freshAcc.ID)
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(positions))
		for _, p := range positions {
			ids = append(ids, p.InstrumentID)
		}
		qs, err := s.Store.QuotesTx(ctx, tx, ids)
		if err != nil {
			return err
		}
		now := s.now()
		for _, listed := range positions {
			p, err := s.Store.MarginPositionTx(ctx, tx, listed.ID)
			if err != nil {
				return err
			}
			if p.AccountID != freshAcc.ID || p.Status != "OPEN" || !p.Quantity.IsPositive() {
				continue
			}
			q, ok := qs[p.InstrumentID]
			if !ok || !s.fullQuoteEligible(q, p.Market, now) {
				// Markets do not overlap. A closed/stale leg must not roll back
				// an eligible leg in the same account; keep it open for the next
				// maintenance run and report it after the transaction.
				deferred = append(deferred, p.Symbol)
				continue
			}
			if err := s.cancelPositionCloseOrdersTx(ctx, tx, freshAcc.ID, p.ID); err != nil {
				return err
			}
			reserved, err := s.Store.ReservedPositionTx(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			if reserved.IsPositive() {
				return fmt.Errorf("position %s still has %s reserved after close-order cancellation", p.ID, reserved.String())
			}
			side := trading.Sell
			if p.Side == "SHORT" {
				side = trading.Buy
			}
			o := storage.Order{AccountID: freshAcc.ID, InstrumentID: p.InstrumentID, Symbol: p.Symbol, Name: p.Name, Market: p.Market, Currency: p.Currency,
				Side: side, Product: rules.Margin, Effect: rules.Close, Type: trading.Market, Quantity: p.Quantity, Status: trading.Active,
				TIF: trading.Day, Mode: freshAcc.Mode, SettlementCurrency: money.JPY, MarginPositionID: p.ID, RuleProfile: p.RuleProfile,
				RuleVersion: p.RuleVersion, CreatedAt: now, AcceptedAt: now, Memo: "forced liquidation"}
			if err := s.Store.InsertOrderTx(ctx, tx, &o); err != nil {
				return err
			}
			if _, err := s.executeFillTx(ctx, tx, &o, q, "FORCED_LIQUIDATION_"+reason, q.Price); err != nil {
				return err
			}
			liquidated = append(liquidated, p)
		}
		if len(liquidated) > 0 && len(deferred) > 0 {
			// Persist the continuation marker in the same transaction as the
			// partial fills. A crash after commit cannot lose the fact that a
			// forced close already started and still has positions deferred.
			if err := s.Store.MarkForcedPendingTx(ctx, tx, freshAcc.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, p := range liquidated {
		s.Store.CreateNotification(ctx, acc.UserID, "FORCED_LIQUIDATION", "強制返済",
			fmt.Sprintf("%s の建玉を強制返済しました。", p.Symbol), map[string]any{"accountId": acc.ID, "positionId": p.ID, "reason": reason})
	}
	if equity, _, eerr := s.Store.Equity(ctx, acc.ID); eerr != nil {
		return len(liquidated), fmt.Errorf("read equity after forced liquidation: %w", eerr)
	} else if equity.IsNegative() {
		if serr := s.Store.SetNegativeEquity(ctx, acc.ID, equity.Abs()); serr != nil {
			return len(liquidated), fmt.Errorf("record negative equity: %w", serr)
		}
	}
	remaining, rerr := s.Store.MarginPositions(ctx, acc.ID, false)
	if rerr != nil {
		return len(liquidated), fmt.Errorf("read remaining positions: %w", rerr)
	}
	if len(remaining) == 0 {
		if cerr := s.Store.ClearMarginCall(ctx, acc.ID); cerr != nil {
			return len(liquidated), fmt.Errorf("clear margin call: %w", cerr)
		}
	}
	if len(liquidated) > 0 {
		s.PublishUser(acc.UserID, "margin.liquidated", map[string]any{"accountId": acc.ID, "reason": reason})
	}
	if len(deferred) > 0 {
		return len(liquidated), fmt.Errorf("forced liquidation deferred: no eligible active quote for %s", strings.Join(deferred, ", "))
	}
	return len(liquidated), nil
}

func (s *Service) forceRiskStillValidTx(ctx context.Context, tx *sql.Tx, accountID, reason string) (bool, storage.MarginState, error) {
	state, err := s.Store.MarginStateTx(ctx, tx, accountID)
	if err != nil {
		return false, storage.MarginState{}, err
	}
	positions, err := s.Store.MarginPositionsTx(ctx, tx, accountID)
	if err != nil {
		return false, storage.MarginState{}, err
	}
	if len(positions) == 0 {
		return false, state, nil
	}
	if reason == "FORCED" {
		return state.CallStatus == "CALL" && strings.HasPrefix(state.CallReason, "FORCED_PENDING"), state, nil
	}
	ids := make([]string, 0, len(positions))
	for _, p := range positions {
		ids = append(ids, p.InstrumentID)
	}
	qs, err := s.Store.QuotesTx(ctx, tx, ids)
	if err != nil {
		return false, state, err
	}
	fx := decimal.NewFromInt(1)
	if hasUSDMarginPosition(positions) {
		fx, _, err = s.Store.LatestFXTx(ctx, tx)
		if err != nil {
			return false, state, err
		}
	}
	assessment, err := s.assessMargin(positions, qs, fx)
	if err != nil {
		return false, state, err
	}
	if !assessment.has {
		return false, state, nil
	}
	switch reason {
	case "EMERGENCY":
		return assessment.emergency, state, nil
	case "DEADLINE":
		return state.CallStatus == "CALL" && state.CallDeadline != nil && !state.CallDeadline.After(s.now()), state, nil
	default:
		return false, state, nil
	}
}

// cancelPositionCloseOrdersTx atomically cancels every open close order that
// reserves this position, plus its OCO sibling group. Reservation release and
// order cancellation are in the same transaction as the forced fill; any
// failure rolls the whole liquidation back and leaves the call deadline intact.
func (s *Service) cancelPositionCloseOrdersTx(ctx context.Context, tx *sql.Tx, accountID, positionID string) error {
	orders, err := s.Store.OpenCloseOrdersForMarginPositionTx(ctx, tx, accountID, positionID)
	if err != nil {
		return err
	}
	groups := map[string]bool{}
	for i := range orders {
		o := &orders[i]
		if !o.Status.Open() {
			continue
		}
		prev := o.Status
		o.Status = trading.Cancelled
		o.ReservedCashAmount, o.ReservedQuantity = decimal.Zero, decimal.Zero
		if err := s.Store.UpdateOrderTx(ctx, tx, o, "CANCELLED", "forced liquidation: reservation released"); err != nil {
			return err
		}
		if err := s.Store.ReleaseReservationsTx(ctx, tx, o.ID, string(prev)); err != nil {
			return err
		}
		if o.OCOGroup != "" {
			groups[o.OCOGroup] = true
		}
	}
	for group := range groups {
		if err := s.cancelOCOGroupTx(ctx, tx, group, "", "forced liquidation: OCO sibling cancelled"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) maintainOrders(ctx context.Context, acc storage.Account) (expired, activated int, err error) {
	orders, err := s.Store.OpenOrdersForAccount(ctx, acc.ID)
	if err != nil {
		return 0, 0, err
	}
	var errs []error
	defer func() {
		if err == nil {
			err = errors.Join(errs...)
		}
	}()
	for _, o := range orders {
		open, _, _, _ := s.Rules.SessionAt(o.Market, s.now())
		now := s.now()
		if o.ExpiresAt != nil && !o.ExpiresAt.After(now) {
			changed := false
			err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
				fresh, err := s.Store.OrderTx(ctx, tx, o.ID)
				if err != nil {
					return err
				}
				if !fresh.Status.Open() {
					return nil
				}
				prev := fresh.Status
				fresh.Status = trading.Expired
				if err := s.Store.UpdateOrderTx(ctx, tx, &fresh, "EXPIRED", "validity elapsed"); err != nil {
					return err
				}
				children, err := s.Store.Children(ctx, tx, fresh.ID)
				if err != nil {
					return err
				}
				for i := range children {
					pv := children[i].Status
					if !pv.Open() {
						continue
					}
					children[i].Status = trading.Expired
					if err := s.Store.UpdateOrderTx(ctx, tx, &children[i], "EXPIRED", "parent expired"); err != nil {
						return err
					}
					if err := s.Store.ReleaseReservationsTx(ctx, tx, children[i].ID, string(pv)); err != nil {
						return err
					}
				}
				changed = true
				return s.Store.ReleaseReservationsTx(ctx, tx, fresh.ID, string(prev))
			})
			if err != nil {
				// One failing order must not hold back the rest of the account.
				errs = append(errs, fmt.Errorf("expire %s: %w", o.ID, err))
				continue
			}
			if changed {
				expired++
				s.PublishUser(acc.UserID, "order.updated", map[string]any{"orderId": o.ID, "status": "EXPIRED", "accountId": acc.ID})
				s.Store.CreateNotification(ctx, acc.UserID, "ORDER_EXPIRED", "注文失効", fmt.Sprintf("%s（%s）の%s注文が期限切れで失効しました", s.instrumentLabel(ctx, o.InstrumentID, o.Symbol), o.Symbol, tradeVerb(o)),
					map[string]any{"orderId": o.ID, "accountId": acc.ID})
			}
			continue
		}
		if open && o.Status == trading.Pending && (o.ParentID == "" || parentFilled(ctx, s, o.ParentID)) {
			changed := false
			err := s.Store.Tx(ctx, func(tx *sql.Tx) error {
				fresh, err := s.Store.OrderTx(ctx, tx, o.ID)
				if err != nil {
					return err
				}
				if fresh.Status != trading.Pending {
					return nil
				}
				t := s.now()
				fresh.Status = trading.Active
				fresh.ActivatedAt = &t
				changed = true
				return s.Store.UpdateOrderTx(ctx, tx, &fresh, "ACTIVATED", "session open")
			})
			if err != nil {
				errs = append(errs, fmt.Errorf("activate %s: %w", o.ID, err))
				continue
			}
			if changed {
				activated++
				s.PublishUser(acc.UserID, "order.updated", map[string]any{"orderId": o.ID, "status": "ACTIVE", "accountId": acc.ID})
			}
		}
	}
	return
}

func accMarket(a storage.Account) rules.Market { return rules.JP }
func parentFilled(ctx context.Context, s *Service, id string) bool {
	p, err := s.Store.Order(ctx, id)
	return err == nil && p.Status == trading.Filled
}

func (s *Service) RunDailyNotifications(ctx context.Context) error {
	users, err := s.Store.UsersWithDailySummary(ctx)
	if err != nil {
		return err
	}
	for _, uid := range users {
		settings, _ := s.Store.Settings(ctx, uid)
		loc := time.UTC
		if l, err := time.LoadLocation(settings.Timezone); err == nil {
			loc = l
		}
		local := s.now().In(loc)
		if local.Hour() < 18 {
			continue
		}
		ov, err := s.Accounts(ctx, uid)
		if err != nil {
			continue
		}
		key := "daily:" + local.Format("2006-01-02")
		body := fmt.Sprintf("総資産 ¥%s / 運用損益 ¥%s", ov.TotalAssetsJPY, ov.TotalInvestmentPNLJPY)
		s.Store.CreateNotificationDedup(ctx, uid, "DAILY_SUMMARY", "日次サマリー", body, map[string]any{"date": local.Format("2006-01-02")}, key)
	}
	return nil
}

func (s *Service) RunHeldEvents(ctx context.Context) error {
	ids, err := s.Store.HeldInstrumentIDs(ctx)
	if err != nil {
		return err
	}
	for _, iid := range ids {
		users, err := s.Store.UserIDsHoldingInstrument(ctx, iid)
		if err != nil || len(users) == 0 {
			continue
		}
		ev, err := s.InstrumentEvents(ctx, iid)
		if err != nil {
			continue
		}
		in, _ := s.Store.Instrument(ctx, iid)
		for _, section := range []string{"earnings", "dividends"} {
			list, _ := ev[section].([]map[string]any)
			for _, e := range list {
				date := fmtAny(e["date"])
				if date == "" {
					date = fmtAny(e["exDate"])
				}
				t, err := time.Parse("2006-01-02", date)
				if err != nil {
					continue
				}
				days := t.Sub(s.now().Truncate(24*time.Hour)).Hours() / 24
				if days < -1 || days > 30 {
					continue
				}
				kind := "EARNINGS_SCHEDULE"
				title := "決算予定"
				if section == "dividends" {
					kind = "DIVIDEND_SCHEDULE"
					title = "配当予定"
				}
				for _, uid := range users {
					key := fmt.Sprintf("event:%s:%s:%s:%s", kind, iid, date, uid)
					s.Store.CreateNotificationDedup(ctx, uid, kind, title, fmt.Sprintf("%s: %s", in.LocalSymbol, date),
						map[string]any{"instrumentId": iid, "date": date, "noCashCreated": true}, key)
				}
			}
		}
	}
	return nil
}
