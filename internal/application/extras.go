package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
)

func (s *Service) Alerts(ctx context.Context, userID string) ([]storage.Alert, error) {
	return s.Store.Alerts(ctx, userID)
}

// notify and notifyOnce record a notice for something that already happened, so
// a failure cannot undo the event; it is logged instead of disappearing.
func (s *Service) notify(ctx context.Context, userID, kind, title, body string, data map[string]any) {
	s.notifyOnce(ctx, userID, kind, title, body, data, "")
}

func (s *Service) notifyOnce(ctx context.Context, userID, kind, title, body string, data map[string]any, dedupeKey string) {
	if _, err := s.Store.CreateNotificationDedup(ctx, userID, kind, title, body, data, dedupeKey); err != nil {
		slog.Error("create notification", "kind", kind, "user", userID, "error", err)
	}
}

// fireAlert notifies before disarming the alert. The notice is deduplicated per
// alert, so a failure on either step is retried by the next matching quote.
func (s *Service) fireAlert(ctx context.Context, a storage.Alert, price, body string, data map[string]any) error {
	if _, err := s.Store.CreateNotificationDedup(ctx, a.UserID, "PRICE_ALERT", "価格アラート", body, data, "alert:"+a.ID); err != nil {
		return err
	}
	return s.Store.TriggerAlert(ctx, a.ID, price)
}

func (s *Service) CreateAlert(ctx context.Context, userID, instrumentID, condition, price string) (storage.Alert, error) {
	in, err := s.instrument(ctx, instrumentID)
	if err != nil {
		return storage.Alert{}, err
	}
	a, err := s.Store.CreateAlert(ctx, userID, instrumentID, in.LocalSymbol, condition, price)
	if err != nil {
		return storage.Alert{}, err
	}
	// Evaluate immediately against the last known price so a current-price
	// alert can fire without waiting for the next poll.
	if q, qerr := s.Store.Quote(ctx, instrumentID); qerr == nil {
		hit := (condition == "ABOVE" && q.Price.GreaterThanOrEqual(a.Price)) || (condition == "BELOW" && q.Price.LessThanOrEqual(a.Price))
		if hit {
			// The alert exists either way; a failure leaves it armed for the next quote.
			if err := s.fireAlert(ctx, a, q.Price.String(),
				s.instrumentLabel(ctx, instrumentID, a.Symbol)+"（"+a.Symbol+"）が "+displayPrice(q.Price, q.Currency)+" に到達しました", map[string]any{"instrumentId": instrumentID, "alertId": a.ID}); err != nil {
				slog.Error("fire price alert", "alert", a.ID, "error", err)
			}
		}
	}
	return a, nil
}

func (s *Service) DeleteAlert(ctx context.Context, userID, id string) error {
	return s.Store.DeleteAlert(ctx, userID, id)
}

func (s *Service) Settings(ctx context.Context, userID string) (storage.Settings, error) {
	return s.Store.Settings(ctx, userID)
}

func (s *Service) UpdateSettings(ctx context.Context, userID string, patch storage.SettingsPatch) (storage.Settings, error) {
	settings, err := s.Store.UpdateSettings(ctx, userID, patch)
	if err == nil {
		s.PublishUser(userID, "settings.updated", nil)
	}
	return settings, err
}

func (s *Service) Notifications(ctx context.Context, userID string, unread bool) ([]storage.Notification, error) {
	return s.Store.Notifications(ctx, userID, 100, unread)
}

func (s *Service) NotificationsPage(ctx context.Context, userID string, before time.Time, beforeID string, limit int, unread bool) ([]storage.Notification, error) {
	return s.Store.NotificationsPage(ctx, userID, before, beforeID, limit, unread)
}

func (s *Service) MarkNotificationsRead(ctx context.Context, userID string, ids []string) error {
	return s.Store.MarkNotificationsRead(ctx, userID, ids)
}

func (s *Service) ChartPrefs(ctx context.Context, userID, accountID, instrumentID string) (map[string]any, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return nil, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	return s.Store.ChartPrefs(ctx, accountID, instrumentID)
}

func (s *Service) SaveChartPrefs(ctx context.Context, userID, accountID, instrumentID string, prefs map[string]any) (map[string]any, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return nil, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	if _, err := s.instrument(ctx, instrumentID); err != nil {
		return nil, err
	}
	if err := s.Store.SaveChartPrefs(ctx, accountID, instrumentID, prefs); err != nil {
		return nil, err
	}
	return prefs, nil
}

func (s *Service) Journal(ctx context.Context, userID, accountID, orderID, instrumentID string) ([]map[string]any, error) {
	return s.Store.Journal(ctx, userID, accountID, orderID, instrumentID, 100)
}

func (s *Service) AddJournal(ctx context.Context, userID, accountID, instrumentID, orderID, body string) (map[string]any, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return nil, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	if orderID != "" {
		order, err := s.Store.OrderOwned(ctx, userID, orderID)
		missing := storage.Err("ORDER_NOT_FOUND", "口座の注文が見つかりません", 404)
		if err != nil {
			return nil, storage.NotFoundAs(err, missing)
		}
		if order.AccountID != accountID {
			return nil, missing
		}
		if instrumentID != "" && order.InstrumentID != instrumentID {
			return nil, storage.Err("VALIDATION", "注文の銘柄が一致しません", 400)
		}
		instrumentID = order.InstrumentID
	}
	return s.Store.AddJournalNote(ctx, userID, accountID, instrumentID, orderID, body)
}

type ConversionQuote struct {
	FromCurrency string `json:"fromCurrency"`
	ToCurrency   string `json:"toCurrency"`
	FromAmount   string `json:"fromAmount"`
	ToAmount     string `json:"toAmount"`
	Rate         string `json:"rate"`
	FXMid        string `json:"fxMid"`
	SpreadJPY    string `json:"spreadJpy"`
	AsOf         string `json:"asOf"`

	toAmount decimal.Decimal
}

func (s *Service) ConvertQuote(ctx context.Context, from, to money.Currency, amount decimal.Decimal) (ConversionQuote, error) {
	if !from.Valid() || !to.Valid() || from == to || !amount.IsPositive() {
		return ConversionQuote{}, storage.Err("VALIDATION", "通貨と金額を確認してください", 400)
	}
	if !amount.Equal(amount.Round(from.Scale())) {
		return ConversionQuote{}, storage.Err("VALIDATION", "通貨の小数桁を確認してください", 400)
	}
	fx, fxTime, err := s.Store.LatestFX(ctx)
	if err != nil {
		return ConversionQuote{}, err
	}
	var converted, rate, spread decimal.Decimal
	if from == money.JPY && to == money.USD {
		rate = decimal.NewFromInt(1).Div(s.Rules.Fees.BuyUSD(fx))
		converted = amount.Mul(rate).Round(4)
		spread = amount.Sub(converted.Mul(fx)).Round(0)
	} else if from == money.USD && to == money.JPY {
		rate = s.Rules.Fees.SellUSD(fx)
		converted = amount.Mul(rate).Round(0)
		spread = amount.Mul(fx.Sub(rate)).Round(0)
	} else {
		return ConversionQuote{}, storage.Err("VALIDATION", "この通貨の組み合わせは両替できません", 400)
	}
	if !converted.IsPositive() {
		return ConversionQuote{}, storage.Err("VALIDATION", "受取額が通貨の最小単位を下回ります", 400)
	}
	return ConversionQuote{FromCurrency: string(from), ToCurrency: string(to), FromAmount: amount.StringFixed(from.Scale()),
		ToAmount: converted.StringFixed(to.Scale()), Rate: rate.StringFixed(8), FXMid: fx.StringFixed(4), SpreadJPY: spread.StringFixed(0),
		AsOf: fxTime.Format(time.RFC3339), toAmount: converted.Round(to.Scale())}, nil
}

// Convert executes a manual FX conversion. It is an internal balance change,
// not external funding, so it does not update the TWR flow chain.
func (s *Service) Convert(ctx context.Context, userID, accountID string, from, to money.Currency, amount decimal.Decimal) (ConversionQuote, error) {
	return s.convert(ctx, userID, accountID, from, to, amount, nil)
}

func (s *Service) ConvertWithKey(ctx context.Context, userID, accountID string, from, to money.Currency, amount decimal.Decimal, meta IdemMeta) (ConversionQuote, error) {
	return s.convert(ctx, userID, accountID, from, to, amount, &meta)
}

func (s *Service) convert(ctx context.Context, userID, accountID string, from, to money.Currency, amount decimal.Decimal, meta *IdemMeta) (ConversionQuote, error) {
	if _, err := s.Store.AccountOwned(ctx, userID, accountID); err != nil {
		return ConversionQuote{}, storage.NotFoundAs(err, storage.Err("ACCOUNT_NOT_FOUND", "口座が見つかりません", 404))
	}
	q, err := s.ConvertQuote(ctx, from, to, amount)
	if err != nil {
		return ConversionQuote{}, err
	}
	err = s.Store.Tx(ctx, func(tx *sql.Tx) error {
		if meta != nil {
			if rec, ok, err := s.Store.IdempotencyTx(ctx, tx, userID, meta.Key); err != nil {
				return err
			} else if ok {
				if rec.RequestHash != meta.Hash {
					return storage.Err("IDEMPOTENCY_CONFLICT", "同じ操作キーで別の内容が送信されました。画面を更新してからやり直してください", 409)
				}
				return json.Unmarshal([]byte(rec.ResponseBody), &q)
			}
		}
		avail, err := s.Store.AvailableCashTx(ctx, tx, accountID, from)
		if err != nil {
			return err
		}
		if avail.LessThan(amount) {
			return storage.Err("INSUFFICIENT_CASH", "両替できる現金が不足しています", 409)
		}
		if err := s.Store.AddCashTx(ctx, tx, accountID, from, amount.Neg(), "CONVERSION_OUT", ""); err != nil {
			return err
		}
		if err := s.Store.AddCashTx(ctx, tx, accountID, to, q.toAmount, "CONVERSION_IN", ""); err != nil {
			return err
		}
		if err := s.Store.BumpAccountVersion(ctx, tx, accountID); err != nil {
			return err
		}
		if meta != nil {
			return s.Store.SaveIdempotencyTx(ctx, tx, userID, meta.Key, meta.Method, meta.Path, meta.Hash, 201, mustJSON(q))
		}
		return nil
	})
	if err != nil {
		return ConversionQuote{}, err
	}
	s.PublishUser(userID, "account.updated", map[string]any{"accountId": accountID})
	return q, nil
}
