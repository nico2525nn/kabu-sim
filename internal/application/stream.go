package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
)

const streamSymbolLimit = 55

// RunQuoteStream is the live provider path. It is started by the server when
// the collector advertises a proven stream or when explicitly forced. The
// subscription manager rebuilds the provider subscription when holdings,
// open orders, alerts, watchlists or viewers change. Polling remains the
// fallback, and a failed stream never substitutes synthetic prices.
func (s *Service) RunQuoteStream(ctx context.Context) {
	if s.Collector == nil {
		return
	}
	backoff := 3 * time.Second
	for ctx.Err() == nil {
		ids, over, total, err := s.Store.SubscriptionSelection(ctx, 200)
		if err != nil {
			slog.Warn("stream subscriptions", "error", err)
			time.Sleep(backoff)
			continue
		}
		if over {
			slog.Warn("stream subscription overcapacity", "total", total)
		}
		instruments, err := s.Store.InstrumentsByIDs(ctx, ids)
		if err != nil {
			slog.Warn("stream instruments", "error", err)
			time.Sleep(backoff)
			continue
		}
		symbols := []string{"USDJPY=X"}
		for _, id := range ids {
			if in, ok := instruments[id]; ok && in.ProviderSymbol != "" && len(symbols) < streamSymbolLimit {
				symbols = append(symbols, in.ProviderSymbol)
			}
		}
		nextSig := strings.Join(symbols, ",")
		streamCtx, cancel := context.WithCancel(ctx)
		watchDone := make(chan struct{})
		go func(expected string) {
			defer close(watchDone)
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-streamCtx.Done():
					return
				case <-ticker.C:
					nids, _, _, e := s.Store.SubscriptionSelection(streamCtx, 200)
					if e != nil {
						continue
					}
					nins, e := s.Store.InstrumentsByIDs(streamCtx, nids)
					if e != nil {
						continue
					}
					ns := []string{"USDJPY=X"}
					for _, id := range nids {
						if in, ok := nins[id]; ok && in.ProviderSymbol != "" && len(ns) < streamSymbolLimit {
							ns = append(ns, in.ProviderSymbol)
						}
					}
					if strings.Join(ns, ",") != expected {
						slog.Info("stream subscription changed", "symbols", len(ns))
						cancel()
						return
					}
				}
			}
		}(nextSig)
		started := time.Now()
		err = s.Collector.Stream(streamCtx, symbols, func(frame marketprovider.StreamFrame) {
			if e := s.applyStreamFrame(ctx, frame); e != nil {
				slog.Warn("stream frame", "error", e)
			}
		})
		cancel()
		<-watchDone
		if ctx.Err() != nil {
			return
		}
		// A closed connection must reconnect with the SAME subscription set.
		// Do not treat "we already used this signature" as an active
		// connection; the watcher only cancels when the set actually changes.
		if time.Since(started) > 30*time.Second {
			backoff = 3 * time.Second
		}
		if err != nil {
			slog.Warn("provider stream disconnected", "error", err)
			time.Sleep(backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
		} else {
			time.Sleep(time.Second)
		}
	}
}

func (s *Service) applyStreamFrame(ctx context.Context, f marketprovider.StreamFrame) error {
	if f.Type != "quote" || f.Data == nil {
		return nil
	}
	symbol := f.Symbol
	if symbol == "" {
		symbol, _ = f.Data["id"].(string)
	}
	if symbol == "" {
		return errors.New("stream quote missing symbol")
	}
	price, ok := streamDecimal(f.Data["price"])
	if !ok || !price.IsPositive() {
		return errors.New("stream quote missing positive price")
	}
	mt, ok := streamTime(f.Data["time"])
	if !ok {
		return errors.New("stream quote missing provider timestamp")
	}
	received := s.now()
	if f.ReceivedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, f.ReceivedAt); err == nil {
			received = t
		}
	}
	if symbol == "USDJPY=X" || symbol == "JPY=X" {
		accepted, err := s.Store.SetFXOrdered(ctx, price, mt.Format(time.RFC3339Nano), "collector-stream")
		if err != nil || !accepted {
			return err
		}
		_ = s.Store.RecordLatency(ctx, "FX:USDJPY", "collector-stream", "stream", mt, received, s.now())
		s.PublishPublic("quote", map[string]any{"instrumentId": "FX:USDJPY", "price": price.String(), "currency": "JPY",
			"marketTime": mt.Format(time.RFC3339Nano), "receivedAt": received.Format(time.RFC3339Nano), "source": "collector-stream", "priceBasis": "TRADED", "marketState": "OPEN", "stale": storage.FXQuoteStale(s.now(), mt)})
		return nil
	}
	in, err := s.Store.InstrumentByProvider(ctx, symbol)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	feedCurrency := ""
	if raw, ok := f.Data["currency"].(string); ok {
		feedCurrency = strings.ToUpper(strings.TrimSpace(raw))
	}
	// The price becomes the latest quote and can fill orders, so its currency must
	// be certain. Yahoo's stream names the venue but not the currency: a supported
	// venue settles it, and anything else (a Seoul price in won, an OTC stock) is
	// left to polling, which reports the currency.
	if feedCurrency == "" {
		venue, _ := f.Data["exchange"].(string)
		if !supportedExchange(in.Market, venue) || !listingCurrency(in.Market, string(in.Currency)) {
			return nil
		}
	} else if feedCurrency != strings.ToUpper(string(in.Currency)) {
		return fmt.Errorf("stream quote currency %s does not match instrument %s", feedCurrency, in.Currency)
	}
	// The stream carries only the price. Without the stored day range the row
	// would be overwritten with zeros, so only a first quote may lack it.
	existing, err := s.Store.Quote(ctx, in.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	q := storage.Quote{InstrumentID: in.ID, Price: price, Currency: in.Currency, PreviousClose: existing.PreviousClose,
		DayHigh: existing.DayHigh, DayLow: existing.DayLow, Volume: existing.Volume, MarketTime: mt, ProviderTime: mt,
		ReceivedAt: received, Source: "collector-stream", PriceBasis: "TRADED", MarketState: existing.MarketState, Stale: false}
	accepted, err := s.Store.UpsertQuoteOrdered(ctx, q, streamRaw(f))
	if err != nil || !accepted {
		return err
	}
	_ = s.Store.RecordLatency(ctx, in.ID, "collector-stream", "stream", mt, received, s.now())
	s.PublishPublic("quote", map[string]any{"instrumentId": in.ID, "symbol": in.LocalSymbol, "price": price.String(),
		"previousClose": q.PreviousClose.String(), "currency": in.Currency, "marketTime": mt.Format(time.RFC3339Nano),
		"receivedAt": received.Format(time.RFC3339Nano), "source": "collector-stream", "priceBasis": "TRADED", "marketState": q.MarketState, "stale": false})
	return s.EvaluateQuote(ctx, in.ID, q)
}

func streamRaw(f marketprovider.StreamFrame) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func streamDecimal(v any) (decimal.Decimal, bool) {
	switch x := v.(type) {
	case float64:
		return decimal.NewFromFloat(x), true
	case json.Number:
		d, err := decimal.NewFromString(x.String())
		return d, err == nil
	case string:
		d, err := decimal.NewFromString(x)
		return d, err == nil
	case int:
		return decimal.NewFromInt(int64(x)), true
	case int64:
		return decimal.NewFromInt(x), true
	}
	return decimal.Zero, false
}

func streamTime(v any) (time.Time, bool) {
	var ms int64
	switch x := v.(type) {
	case float64:
		ms = int64(x)
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			return time.Time{}, false
		}
		ms = n
	case int64:
		ms = x
	case int:
		ms = int64(x)
	case string:
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t.UTC(), true
		}
		if n, err := decimal.NewFromString(x); err == nil {
			ms = n.IntPart()
		} else {
			return time.Time{}, false
		}
	}
	if ms <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(ms).UTC(), true
}

// StartQuoteStream applies the server's activation policy. Auto mode starts
// only when the collector advertises an implemented stream (or a recent real
// delivery); it never treats a static "proven" flag as health. Explicit
// KABU_QUOTE_STREAM=true is an operator override; "false" disables. The stream
// runs alongside REST polling, which remains the fallback.
func (s *Service) StartQuoteStream(ctx context.Context, mode string) bool {
	if s.Collector == nil || mode == "false" {
		return false
	}
	if mode == "true" {
		go s.RunQuoteStream(ctx)
		return true
	}
	hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	cap, err := s.Collector.Health(hctx)
	cancel()
	if err == nil && (cap.StreamAvailable || cap.QuoteStream) {
		go s.RunQuoteStream(ctx)
		return true
	}
	// The collector may start after the server. Keep a bounded-backoff
	// supervisor so a later provider becomes active without a server restart.
	go s.superviseQuoteStream(ctx)
	return false
}

func (s *Service) superviseQuoteStream(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cap, err := s.Collector.Health(hctx)
		cancel()
		if err == nil && (cap.StreamAvailable || cap.QuoteStream) {
			slog.Info("provider stream activated after startup retry")
			s.RunQuoteStream(ctx)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 15*time.Second {
			backoff *= 2
		}
	}
}
