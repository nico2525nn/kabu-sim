package application

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
)

type TransferPreview struct {
	FromAccountID string           `json:"fromAccountId"`
	ToAccountID   string           `json:"toAccountId"`
	ValueJPY      string           `json:"valueJpy"`
	Items         []map[string]any `json:"items"`
	Warnings      []string         `json:"warnings"`
	CanSubmit     bool             `json:"canSubmit"`
}

func (s *Service) PreviewTransfer(ctx context.Context, userID string, in storage.TransferInput) (TransferPreview, error) {
	if in.FromAccountID == in.ToAccountID {
		return TransferPreview{}, storage.Err("VALIDATION", "移行元と移行先が同じです", 400)
	}
	if _, err := s.Store.AccountOwned(ctx, userID, in.FromAccountID); err != nil {
		return TransferPreview{}, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "移行元口座が見つかりません", 404))
	}
	if _, err := s.Store.AccountOwned(ctx, userID, in.ToAccountID); err != nil {
		return TransferPreview{}, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "移行先口座が見つかりません", 404))
	}
	fx, ferr := s.fxRate(ctx)
	total := decimal.Zero
	items := []map[string]any{}
	warnings := []string{}
	requested := map[money.Currency]decimal.Decimal{}
	for _, c := range in.Cash {
		amt, err := money.ParseNumber(c.Amount)
		if err != nil {
			return TransferPreview{}, storage.Err("VALIDATION", "現金移行の金額が不正です", 400)
		}
		if amt.IsPositive() && c.Currency.Valid() {
			// Same limit the commit enforces, so confirmation never promises a transfer that will be refused.
			// Rows in the same currency draw on one balance, so compare their running total.
			requested[c.Currency] = requested[c.Currency].Add(amt)
			avail, err := s.Store.AvailableCash(ctx, in.FromAccountID, c.Currency)
			if err != nil {
				return TransferPreview{}, err
			}
			if requested[c.Currency].GreaterThan(avail) {
				return TransferPreview{CanSubmit: false, Warnings: []string{"移行可能な現金が不足しています"}}, nil
			}
			v := amt
			if c.Currency == money.USD {
				if ferr != nil {
					return TransferPreview{}, ferr
				}
				v = amt.Mul(fx)
			}
			total = total.Add(v)
			items = append(items, map[string]any{"kind": "CASH", "currency": c.Currency, "amount": amt.String(), "valueJpy": v.Round(0).StringFixed(0)})
		}
	}
	holdings, err := s.Store.Holdings(ctx, in.FromAccountID)
	if err != nil {
		return TransferPreview{}, err
	}
	hmap := map[string]storage.Holding{}
	for _, h := range holdings {
		hmap[h.InstrumentID] = h
	}
	spotRequested := map[string]decimal.Decimal{}
	for _, sp := range in.Spot {
		h, ok := hmap[sp.InstrumentID]
		if !ok {
			return TransferPreview{CanSubmit: false, Warnings: []string{"保有がありません"}}, nil
		}
		qty, err := money.ParseNumber(sp.Quantity)
		if err != nil {
			return TransferPreview{}, storage.Err("VALIDATION", "株数が不正です", 400)
		}
		spotRequested[sp.InstrumentID] = spotRequested[sp.InstrumentID].Add(qty)
		if spotRequested[sp.InstrumentID].GreaterThan(h.Quantity) {
			return TransferPreview{CanSubmit: false, Warnings: []string{"株数が保有を超えています"}}, nil
		}
		q, err := s.Store.Quote(ctx, sp.InstrumentID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return TransferPreview{}, err
		}
		if err != nil {
			warnings = append(warnings, "株価がないため評価できません。移行は実行できません。")
			continue
		}
		rate := fx
		if h.Currency == money.USD && ferr != nil {
			return TransferPreview{}, ferr
		}
		if h.Currency == money.JPY {
			rate = decimal.NewFromInt(1)
		}
		v := qty.Mul(q.Price).Mul(rate).Round(0)
		total = total.Add(v)
		items = append(items, map[string]any{"kind": "SPOT", "instrumentId": sp.InstrumentID, "symbol": h.Symbol, "quantity": qty.String(),
			"price": q.Price.String(), "priceTime": q.MarketTime.Format(time.RFC3339), "valueJpy": v.StringFixed(0)})
	}
	positions, err := s.Store.MarginPositions(ctx, in.FromAccountID, false)
	if err != nil {
		return TransferPreview{}, err
	}
	pmap := map[string]storage.MarginPosition{}
	for _, p := range positions {
		pmap[p.ID] = p
	}
	marginRequested := map[string]decimal.Decimal{}
	for _, mp := range in.Margin {
		p, ok := pmap[mp.PositionID]
		if !ok {
			return TransferPreview{CanSubmit: false, Warnings: []string{"信用建玉が見つかりません"}}, nil
		}
		qty, err := money.ParseNumber(mp.Quantity)
		if err != nil {
			return TransferPreview{}, storage.Err("VALIDATION", "建玉数量が不正です", 400)
		}
		marginRequested[mp.PositionID] = marginRequested[mp.PositionID].Add(qty)
		if marginRequested[mp.PositionID].GreaterThan(p.Quantity) {
			return TransferPreview{CanSubmit: false, Warnings: []string{"建玉数量を超えています"}}, nil
		}
		q, err := s.Store.Quote(ctx, p.InstrumentID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return TransferPreview{}, err
		}
		if err != nil {
			warnings = append(warnings, "株価がないため信用建玉を評価できません。")
			continue
		}
		rate := fx
		if p.Currency == money.USD && ferr != nil {
			return TransferPreview{}, ferr
		}
		if p.Currency == money.JPY {
			rate = decimal.NewFromInt(1)
		}
		extraI, extraB, err := s.Store.ProjectMarginAccrual(ctx, p.ID, s.now())
		if err != nil {
			return TransferPreview{}, err
		}
		p.AccruedInterestJPY = p.AccruedInterestJPY.Add(extraI)
		p.AccruedBorrowJPY = p.AccruedBorrowJPY.Add(extraB)
		share := p.Share(qty)
		eq := share.EquityJPY(p.PNL(q.Price, qty).Mul(rate))
		total = total.Add(eq)
		items = append(items, map[string]any{"kind": "MARGIN", "positionId": p.ID, "instrumentId": p.InstrumentID, "symbol": p.Symbol, "currency": p.Currency,
			"side": p.Side, "quantity": qty.String(), "entryPrice": p.EntryPrice.String(), "valueJpy": eq.StringFixed(0),
			"accruedFeesJpy": share.AccruedJPY().StringFixed(0), "openedAt": p.OriginalOpenedAt.Format(time.RFC3339)})
	}
	preview := TransferPreview{FromAccountID: in.FromAccountID, ToAccountID: in.ToAccountID, ValueJPY: total.Round(0).StringFixed(0),
		Items: items, Warnings: warnings, CanSubmit: len(items) > 0 && len(warnings) == 0}
	return preview, nil
}

func (s *Service) TransferWithKey(ctx context.Context, userID string, in storage.TransferInput, meta IdemMeta) (storage.TransferResult, error) {
	in.UserID = userID
	res, err := s.Store.TransferWithKey(ctx, in, storage.IdemCommand{Key: meta.Key, Hash: meta.Hash, Method: meta.Method, Path: meta.Path})
	if err != nil {
		return storage.TransferResult{}, err
	}
	s.PublishUser(userID, "transfer", map[string]any{"fromAccountId": in.FromAccountID, "toAccountId": in.ToAccountID, "transferId": res.ID})
	s.notify(ctx, userID, "TRANSFER", "口座間移行", "資産を移行しました", map[string]any{"transferId": res.ID,
		"fromAccountId": in.FromAccountID, "toAccountId": in.ToAccountID, "valueJpy": res.ValueJPY})
	return res, nil
}

func (s *Service) Transfer(ctx context.Context, userID string, in storage.TransferInput) (storage.TransferResult, error) {
	in.UserID = userID
	if len(in.Cash) == 0 && len(in.Spot) == 0 && len(in.Margin) == 0 {
		return storage.TransferResult{}, storage.Err("VALIDATION", "移行する資産がありません", 400)
	}
	res, err := s.Store.Transfer(ctx, in)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.TransferResult{}, storage.Err("FORBIDDEN", "口座を操作できません", 403)
		}
		return storage.TransferResult{}, err
	}
	s.PublishUser(userID, "transfer", map[string]any{"fromAccountId": in.FromAccountID, "toAccountId": in.ToAccountID, "transferId": res.ID})
	s.notify(ctx, userID, "TRANSFER", "口座間移行", "資産を移行しました", map[string]any{"transferId": res.ID,
		"fromAccountId": in.FromAccountID, "toAccountId": in.ToAccountID, "valueJpy": res.ValueJPY})
	return res, nil
}

func (s *Service) Transfers(ctx context.Context, userID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT id,from_account_id,to_account_id,status,note,created_at FROM transfers WHERE user_id=? ORDER BY created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, from, to, status, note, at string
		if err := rows.Scan(&id, &from, &to, &status, &note, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "fromAccountId": from, "toAccountId": to, "status": status, "note": note, "createdAt": at})
	}
	return out, rows.Err()
}
