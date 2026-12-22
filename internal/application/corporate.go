package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
)

// RefreshCorporateActions fetches versioned split/dividend metadata for held
// and still-active instruments. Failed provider calls do not replace cached
// actions and never create synthetic payments.
func (s *Service) RefreshCorporateActions(ctx context.Context) error {
	if s.Collector == nil {
		return nil
	}
	ids, err := s.Store.CorporateActionInstrumentIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		in, err := s.Store.Instrument(ctx, id)
		if err != nil {
			slog.Warn("corporate actions instrument", "instrument", id, "error", err)
			continue
		}
		if in.ProviderSymbol == "" {
			continue
		}
		resp, err := s.Collector.CorporateActions(ctx, in.ProviderSymbol)
		if err != nil || len(resp.Errors) > 0 {
			slog.Warn("corporate actions provider", "symbol", in.LocalSymbol, "error", err, "provider", resp.Errors)
			continue
		}
		type divGroup struct {
			ex         string
			cash       decimal.Decimal
			payDates   map[string]bool
			items      []marketprovider.CorporateActionItem
			currency   money.Currency
			providerID string
		}
		type actionRow struct {
			key        string
			actionType string
			ex         string
			pay        string
			ratio      decimal.Decimal
			cash       decimal.Decimal
			currency   money.Currency
			payload    []marketprovider.CorporateActionItem
		}
		rows := map[string]*actionRow{}
		divs := map[string]*divGroup{}
		seenNoID := map[string]bool{}
		for _, item := range resp.Actions {
			ex := strings.TrimSpace(item.ExDate)
			if len(ex) >= 10 {
				ex = ex[:10]
			}
			if _, err := time.Parse("2006-01-02", ex); err != nil {
				slog.Warn("corporate action skipped", "instrument", id, "type", item.Type, "error", err)
				continue
			}
			pay := strings.TrimSpace(item.PayDate)
			if len(pay) >= 10 {
				pay = pay[:10]
			}
			if pay != "" {
				if _, err := time.Parse("2006-01-02", pay); err != nil {
					pay = ""
				}
			}
			// A split is only a ratio, but cash in an unknown currency must not be
			// paid out as if it were the listing's.
			currency := money.Currency(item.Currency)
			if !currency.Valid() {
				if item.Type == "DIVIDEND" {
					slog.Warn("corporate action skipped", "instrument", id, "type", item.Type, "date", ex, "currency", item.Currency)
					continue
				}
				currency = in.Currency
			}
			switch item.Type {
			case "SPLIT":
				ratio, err := money.ParseNumber(item.Ratio)
				if err != nil {
					slog.Warn("corporate action skipped", "instrument", id, "type", item.Type, "date", ex, "error", err)
				}
				if !ratio.IsPositive() {
					continue
				}
				key := fmt.Sprintf("%s|SPLIT|%s", id, ex)
				if item.ID != "" {
					key = fmt.Sprintf("%s|SPLIT|id:%s", id, item.ID)
				}
				rows[key] = &actionRow{key: key, actionType: "SPLIT", ex: ex, ratio: ratio, currency: currency, payload: []marketprovider.CorporateActionItem{item}}
			case "DIVIDEND":
				cash, err := money.ParseNumber(item.Amount)
				if err != nil {
					slog.Warn("corporate action skipped", "instrument", id, "type", item.Type, "date", ex, "error", err)
					continue
				}
				if item.ID == "" {
					// Exact duplicate provider rows without an id are one
					// canonical payment. Distinct amounts (regular+special)
					// still sum; indistinguishable equal rows cannot be proven
					// to be two payments, so they are not double-paid.
					sig := fmt.Sprintf("%s|%s|%s|%s|%s", ex, currency, pay, cash.String(), item.Source)
					if seenNoID[sig] {
						continue
					}
					seenNoID[sig] = true
				}
				key := fmt.Sprintf("%s|DIVIDEND|%s|%s", id, ex, currency)
				if item.ID != "" {
					key = fmt.Sprintf("%s|DIVIDEND|id:%s", id, item.ID)
				}
				g := divs[key]
				if g == nil {
					g = &divGroup{ex: ex, payDates: map[string]bool{}, currency: currency, providerID: item.ID}
					divs[key] = g
				}
				if item.ID != "" {
					// A stable provider event id is one payment. Rows with the
					// same id may carry partial fields (history amount, calendar
					// pay date); merge partial fields without zeroing/erasing.
					if cash.IsPositive() {
						g.cash = cash
					}
				} else {
					// Yahoo has no per-dividend id. Canonical aggregate per
					// instrument/local ex-date/currency: regular + special are
					// summed once per ingestion, never silently dropped. A
					// missing amount contributes zero and does not erase a known
					// amount.
					if cash.IsPositive() {
						g.cash = g.cash.Add(cash)
					}
				}
				g.items = append(g.items, item)
				if pay != "" {
					g.payDates[pay] = true
				}
			}
		}
		keys := []string{}
		for k := range rows {
			keys = append(keys, k)
		}
		for k := range divs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if row := rows[key]; row != nil {
				payload, _ := json.Marshal(row.payload)
				_, err := s.Store.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: row.key, InstrumentID: id, ActionType: row.actionType,
					ExDate: row.ex, Ratio: row.ratio, Currency: row.currency, Status: "VERIFIED", Source: resp.Provider,
					ProviderVersion: s.Rules.Version, PayloadJSON: string(payload)})
				if err != nil {
					slog.Warn("corporate action upsert", "error", err)
				}
				continue
			}
			g := divs[key]
			if g == nil || !g.cash.IsPositive() {
				continue
			}
			pay := ""
			if len(g.payDates) == 1 {
				for d := range g.payDates {
					pay = d
				}
			}
			status := "EX_DATE_ONLY"
			if pay != "" {
				status = "VERIFIED_PAY_DATE"
			}
			payload, _ := json.Marshal(g.items)
			_, err := s.Store.UpsertCorporateAction(ctx, storage.CorporateAction{ActionKey: key, InstrumentID: id, ActionType: "DIVIDEND",
				ExDate: g.ex, PayDate: pay, Ratio: decimal.NewFromInt(1), CashAmount: g.cash,
				Currency: g.currency, Status: status, Source: resp.Provider, ProviderVersion: s.Rules.Version, PayloadJSON: string(payload)})
			if err != nil {
				slog.Warn("corporate action upsert", "error", err)
			}
		}
	}
	return s.ApplyCorporateActions(ctx)
}

// ApplyCorporateActions applies pending splits and verified dividends
// idempotently. Historical bars are intentionally not rewritten: Yahoo bars
// already have a documented split-adjusted basis.
func (s *Service) ApplyCorporateActions(ctx context.Context) error {
	actions, err := s.Store.PendingCorporateActions(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, a := range actions {
		users, err := s.Store.UserIDsHoldingInstrument(ctx, a.InstrumentID)
		if err != nil {
			return err
		}
		n, err := s.Store.ApplyCorporateAction(ctx, a.ID)
		if err != nil {
			// It is retried next time; the actions behind it must not wait.
			failed = errors.Join(failed, fmt.Errorf("corporate action %s: %w", a.ID, err))
			continue
		}
		if n > 0 {
			for _, uid := range users {
				s.PublishUser(uid, "account.updated", map[string]any{"instrumentId": a.InstrumentID, "corporateAction": a.ID})
			}
		}
	}
	return failed
}
