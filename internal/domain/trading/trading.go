// Package trading holds pure order validation, estimation and matching rules.
// The package has no database, clock or network dependency.
package trading

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Side string

const (
	Buy  Side = "BUY"
	Sell Side = "SELL"
)

func (s Side) Valid() bool { return s == Buy || s == Sell }

type OrderType string

const (
	Market OrderType = "MARKET"
	Limit  OrderType = "LIMIT"
	Stop   OrderType = "STOP"
	OCO    OrderType = "OCO"
)

func (t OrderType) Valid() bool {
	return t == Market || t == Limit || t == Stop || t == OCO
}

type TIF string

const (
	Day TIF = "DAY"
	GTC TIF = "GTC"
	GTD TIF = "GTD"
)

func (t TIF) Valid() bool { return t == Day || t == GTC || t == GTD }

type Status string

const (
	Pending   Status = "PENDING" // reserved outside session, child awaiting activation, or awaiting quote
	Active    Status = "ACTIVE"  // accepted and eligible for matching
	Filled    Status = "FILLED"
	Cancelled Status = "CANCELLED"
	Expired   Status = "EXPIRED"
	Rejected  Status = "REJECTED"
)

func (s Status) Open() bool { return s == Pending || s == Active }

type Request struct {
	AccountID          string
	InstrumentID       string
	Symbol             string
	Market             rules.Market
	Currency           money.Currency
	Side               Side
	Product            rules.Product
	Effect             rules.Effect
	Type               OrderType
	Quantity           decimal.Decimal
	AmountJPY          decimal.Decimal // easy mode only
	TIF                TIF
	LimitPrice         decimal.Decimal
	StopPrice          decimal.Decimal
	TakeProfitPrice    decimal.Decimal
	StopLossPrice      decimal.Decimal
	SettlementCurrency money.Currency
	Memo               string
	Mode               rules.Mode
	ValidUntil         *time.Time
	ParentID           string
	OCOGroup           string
	ExitKind           string
	MarginPositionID   string
}

type ComposeRequest struct {
	AccountID          string
	InstrumentID       string
	Symbol             string
	Market             rules.Market
	Currency           money.Currency
	Mode               rules.Mode
	Side               Side
	Product            rules.Product
	Effect             rules.Effect
	Type               OrderType
	Quantity           decimal.Decimal
	LimitPrice         decimal.Decimal
	StopPrice          decimal.Decimal
	TakeProfitPrice    decimal.Decimal
	StopLossPrice      decimal.Decimal
	TIF                TIF
	SettlementCurrency money.Currency
	Memo               string
	ValidUntil         *time.Time
}

func ValidateRequest(req Request, lot decimal.Decimal, full bool) error {
	if !req.Side.Valid() {
		return errors.New("side must be BUY or SELL")
	}
	if !req.Type.Valid() {
		return errors.New("unsupported order type")
	}
	if !req.TIF.Valid() {
		return errors.New("time in force must be DAY, GTC or GTD")
	}
	if !req.Qty().IsPositive() {
		return errors.New("quantity must be positive")
	}
	if req.Type == Limit && !req.LimitPrice.IsPositive() {
		return errors.New("limit price is required")
	}
	if req.Type == Stop && !req.StopPrice.IsPositive() {
		return errors.New("stop price is required")
	}
	if req.Type == OCO && (!req.LimitPrice.IsPositive() || !req.StopPrice.IsPositive()) {
		return errors.New("OCO requires limit and stop prices")
	}
	if req.Product == rules.Margin && req.Effect == rules.Close && !req.Qty().IsPositive() {
		return errors.New("margin close requires a position quantity")
	}
	if full && lot.GreaterThan(decimal.Zero) {
		if req.Market == rules.JP && !req.Qty().Mod(lot).IsZero() {
			return fmt.Errorf("JP full orders must be a multiple of %.0f shares", lot.InexactFloat64())
		}
		if req.Market == rules.US && !req.Qty().Equal(req.Qty().Truncate(0)) {
			return errors.New("US full orders require whole shares; use easy mode for fractions")
		}
	}
	if req.Mode == rules.Easy {
		if req.Product != rules.Cash {
			return errors.New("easy mode supports cash only")
		}
		if req.Type != Market {
			return errors.New("easy mode uses immediate amount orders")
		}
	}
	return nil
}

// Qty returns the effective quantity for validation; easy Buy amount orders
// are accepted as amount requests and quantity is computed at estimate time.
func (r Request) Qty() decimal.Decimal {
	if r.Mode == rules.Easy && r.AmountJPY.IsPositive() && r.Quantity.IsZero() {
		return decimal.NewFromInt(1)
	}
	return r.Quantity
}

type EstimateInput struct {
	Request                  Request
	Price                    decimal.Decimal // live or limit reference in instrument currency
	FX                       decimal.Decimal // JPY per USD (mid), 1 for JPY
	FeePolicy                rules.FeePolicy
	MarginTerms              rules.MarginTerms
	ExistingMarginDepositJPY decimal.Decimal
	AvailableCash            money.Money // in settlement currency
	AvailableQuantity        decimal.Decimal
	IsEasy                   bool
	MarketOpen               bool
}

type Estimate struct {
	Quantity            decimal.Decimal
	Price               decimal.Decimal
	GrossNative         money.Money
	Commission          money.Money
	SECFee              money.Money
	FeesNative          money.Money
	FXRate              decimal.Decimal
	FXSpreadJPY         money.Money
	TotalNative         money.Money
	TotalJPY            money.Money
	MarginDepositJPY    money.Money
	RequiredCash        money.Money
	AvailableCash       money.Money
	AvailableQuantity   decimal.Decimal
	CanSubmit           bool
	Reasons             []string
	ReservationCurrency money.Currency
	Policy              string
	Easy                bool
}

// Estimate computes a deterministic preview. It intentionally does not query
// prices or balances; callers pass frozen inputs.
func EstimateOrder(in EstimateInput) (Estimate, error) {
	req := in.Request
	if !in.Price.IsPositive() {
		return Estimate{}, errors.New("a valid price is required")
	}
	if !in.FX.IsPositive() {
		return Estimate{}, errors.New("a valid FX rate is required")
	}
	out := Estimate{Price: in.Price, FXRate: in.FX, AvailableCash: in.AvailableCash, AvailableQuantity: in.AvailableQuantity, Easy: in.IsEasy}
	out.Reasons = []string{}
	out.CanSubmit = true

	market := req.Market
	ccy := req.Currency
	if !ccy.Valid() {
		ccy = rules.ByMarket(market).Currency
	}
	settle := req.SettlementCurrency
	if !settle.Valid() {
		settle = ccy
	}
	out.ReservationCurrency = settle

	var qty decimal.Decimal
	var gross decimal.Decimal
	if in.IsEasy {
		if req.AmountJPY.LessThan(decimal.NewFromInt(1000)) && (req.Side == Buy || req.Quantity.IsZero()) {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "minimum easy amount is ¥1,000")
			return out, nil
		}
		rate := decimal.NewFromInt(1)
		if ccy == money.USD {
			rate = in.FX
			if settle == money.JPY {
				rate = in.FeePolicy.BuyUSD(in.FX)
			}
		}
		// Initial budget in instrument currency.
		budgetNative := req.AmountJPY.Div(rate)
		if req.Side == Buy {
			// Solve gross + commission(gross) <= budgetNative with two
			// iterations (the US rate is linear below its cap).
			gross = budgetNative
			for i := 0; i < 3; i++ {
				fee := in.FeePolicy.Commission(market, rules.Cash, string(req.Side), money.Money{Amount: gross, Currency: ccy})
				gross = budgetNative.Sub(fee.Amount)
			}
			if gross.IsNegative() {
				gross = decimal.Zero
			}
			qty = gross.Div(in.Price)
		} else {
			if req.Quantity.IsPositive() {
				qty = decimal.Min(req.Quantity, in.AvailableQuantity)
				if in.AvailableQuantity.IsZero() {
					qty = req.Quantity
				}
			} else if in.AvailableQuantity.IsPositive() {
				qty = decimal.Min(budgetNative.Div(in.Price), in.AvailableQuantity)
			} else {
				qty = budgetNative.Div(in.Price)
			}
			gross = qty.Mul(in.Price)
		}
		// Amount-derived orders use six places. An explicit sell quantity
		// can be an exact server-owned holding after a reverse split.
		if req.Side != Sell || !req.Quantity.IsPositive() {
			qty = qty.RoundFloor(6)
		}
		if qty.IsZero() {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "amount is too small for this price")
			return out, nil
		}
	} else {
		qty = req.Quantity
		gross = qty.Mul(in.Price)
	}

	// The executable quantity is truncated for amount orders. Price that
	// quantity, rather than the pre-truncation budget used to solve for it.
	gross = qty.Mul(in.Price)
	out.Quantity = qty
	out.GrossNative = money.Money{Amount: gross.Round(4), Currency: ccy}
	fee := in.FeePolicy.Compute(market, req.Product, string(req.Side), out.GrossNative)
	out.Commission = fee.Commission
	out.SECFee = fee.SECFee
	out.FeesNative = money.Money{Amount: fee.Total.Amount, Currency: ccy}

	if ccy == money.USD {
		fxJPY := in.FX
		if settle == money.JPY && req.Product != rules.Margin {
			if req.Side == Buy {
				fxJPY = in.FeePolicy.BuyUSD(in.FX)
			} else {
				fxJPY = in.FeePolicy.SellUSD(in.FX)
			}
		}
		out.FXRate = fxJPY
		out.FXSpreadJPY = money.Money{Amount: fxJPY.Sub(in.FX).Abs().Mul(gross).Round(0), Currency: money.JPY}
	}

	costNative := out.GrossNative.Amount
	if req.Side == Buy {
		costNative = costNative.Add(out.FeesNative.Amount)
	} else {
		costNative = costNative.Sub(out.FeesNative.Amount)
	}
	out.TotalNative = money.Money{Amount: costNative.Round(ccy.Scale()), Currency: ccy}

	if ccy == money.USD {
		jpy := out.TotalNative.Amount.Mul(out.FXRate).Round(0)
		out.TotalJPY = money.Money{Amount: jpy, Currency: money.JPY}
	} else {
		out.TotalJPY = money.Money{Amount: out.TotalNative.Amount.Round(0), Currency: money.JPY}
	}

	if req.Product == rules.Margin && req.Effect == rules.Open {
		notionalJPY := out.GrossNative.Amount
		feeJPY := out.FeesNative.Amount
		if ccy == money.USD {
			notionalJPY = notionalJPY.Mul(in.FX)
			feeJPY = feeJPY.Mul(in.FX)
		}
		dep := notionalJPY.Mul(in.MarginTerms.InitialRate).Round(0)
		remainingMinimum := decimal.Max(decimal.Zero, in.MarginTerms.MinimumDepositJPY.Sub(in.ExistingMarginDepositJPY))
		if dep.LessThan(remainingMinimum) {
			dep = remainingMinimum
		}
		out.MarginDepositJPY = money.Money{Amount: dep, Currency: money.JPY}
		out.RequiredCash = money.Money{Amount: dep.Add(feeJPY).Round(0), Currency: money.JPY}
		out.ReservationCurrency = money.JPY
	} else if req.Product == rules.Margin && req.Effect == rules.Close {
		// Closing consumes/reserves the position, not free cash. If the loss
		// exceeds the deposit, execution is allowed and cash may go negative.
		out.RequiredCash = money.Zero(money.JPY)
		out.ReservationCurrency = money.JPY
	} else if req.Side == Buy {
		// For non-JPY settlement with JPY account cash, reserve JPY. For
		// USD settlement, reserve USD.
		if settle == money.JPY && ccy == money.USD {
			out.RequiredCash = out.TotalJPY
		} else {
			out.RequiredCash = out.TotalNative
		}
		// Market/stop orders reserve an additional 5% against quote movement.
		if !in.IsEasy && (req.Type == Market || req.Type == Stop) {
			buffer := out.RequiredCash.Amount.Mul(decimal.RequireFromString("0.05")).Round(0)
			out.RequiredCash = money.Money{Amount: out.RequiredCash.Amount.Add(buffer), Currency: out.RequiredCash.Currency}
		}
	} else {
		out.RequiredCash = money.Zero(settle)
	}

	if req.Product == rules.Margin && req.Effect == rules.Open {
		avail := in.AvailableCash.Amount
		if in.AvailableCash.Currency != money.JPY {
			avail = in.AvailableCash.Amount.Mul(in.FX)
		}
		if avail.LessThan(out.RequiredCash.Amount) {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "insufficient cash for margin deposit (JPY 300,000 minimum applies)")
		}
	} else if req.Product == rules.Margin && req.Effect == rules.Close {
		// No cash requirement; sellable quantity is checked below.
		if in.AvailableQuantity.LessThan(out.Quantity) {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "insufficient position quantity")
		}
	} else if req.Side == Buy {
		if out.RequiredCash.Amount.GreaterThan(in.AvailableCash.Amount) {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "insufficient cash")
		}
	} else {
		if in.AvailableQuantity.LessThan(out.Quantity) {
			out.CanSubmit = false
			out.Reasons = append(out.Reasons, "insufficient sellable quantity")
		}
	}
	if req.Product == rules.Margin && req.Effect == rules.Open && req.Mode == rules.Easy {
		out.CanSubmit = false
		out.Reasons = append(out.Reasons, "easy mode blocks new margin positions")
	}
	out.Policy = "kabu-sim-estimate/" + rules.RuleSetVersion
	return out, nil
}

// Fillable reports whether the quote satisfies the order at the given time.
// For limit orders the fill price is the quote when it is at least as good as
// the limit. Stop orders first trigger, then fill at the next eligible quote.
func Fillable(req Request, quote decimal.Decimal) (bool, decimal.Decimal) {
	switch req.Type {
	case Market:
		return true, quote
	case Limit:
		if req.Side == Buy && quote.LessThanOrEqual(req.LimitPrice) {
			return true, quote
		}
		if req.Side == Sell && quote.GreaterThanOrEqual(req.LimitPrice) {
			return true, quote
		}
		return false, decimal.Zero
	case Stop:
		if req.Side == Buy && quote.GreaterThanOrEqual(req.StopPrice) {
			return true, quote
		}
		if req.Side == Sell && quote.LessThanOrEqual(req.StopPrice) {
			return true, quote
		}
		return false, decimal.Zero
	case OCO:
		// OCO is represented as two sibling orders; this helper treats a
		// composite request as a stop-limit pair, stop priority on ambiguity.
		if req.Side == Buy {
			if quote.GreaterThanOrEqual(req.StopPrice) {
				return true, quote
			}
			if quote.LessThanOrEqual(req.LimitPrice) {
				return true, quote
			}
		} else {
			if quote.LessThanOrEqual(req.StopPrice) {
				return true, quote
			}
			if quote.GreaterThanOrEqual(req.LimitPrice) {
				return true, quote
			}
		}
		return false, decimal.Zero
	}
	return false, decimal.Zero
}

// StopTriggered checks only the stop leg.
func StopTriggered(side Side, stop, quote decimal.Decimal) bool {
	if !stop.IsPositive() || quote.IsZero() {
		return false
	}
	if side == Buy {
		return quote.GreaterThanOrEqual(stop)
	}
	return quote.LessThanOrEqual(stop)
}

// TakeProfitTriggered checks only the take-profit limit leg.
func TakeProfitTriggered(side Side, limit, quote decimal.Decimal) bool {
	if !limit.IsPositive() || quote.IsZero() {
		return false
	}
	if side == Sell {
		return quote.GreaterThanOrEqual(limit)
	}
	return quote.LessThanOrEqual(limit)
}

// OCOAmbiguous returns true when both legs are crossed by an OHLC bar and the
// bar cannot establish which came first. The caller must consult finer data
// and, if still unresolved, fill the stop-loss leg.
func OCOAmbiguous(side Side, stop, takeProfit, high, low decimal.Decimal) bool {
	if !stop.IsPositive() || !takeProfit.IsPositive() || high.IsZero() || low.IsZero() {
		return false
	}
	if side == Sell {
		return high.GreaterThanOrEqual(takeProfit) && low.LessThanOrEqual(stop)
	}
	return low.LessThanOrEqual(takeProfit) && high.GreaterThanOrEqual(stop)
}

// ValidityEnd chooses the expiry timestamp. DAY orders expire at the next
// regular session close; GTC has no automatic expiry; GTD uses the supplied
// UTC time.
func ValidityEnd(tif TIF, now, sessionClose time.Time, validUntil *time.Time) *time.Time {
	switch tif {
	case Day:
		t := sessionClose
		return &t
	case GTD:
		if validUntil != nil {
			t := validUntil.UTC()
			return &t
		}
	}
	return nil
}

func TrimMemo(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 140 {
		return string(r[:140])
	}
	return s
}
