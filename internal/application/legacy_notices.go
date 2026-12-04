package application

import (
	"context"
	"fmt"
)

// RewriteLegacyNotices rewords execution notices stored by earlier builds
// ("7203 BUY 31.9 @ 3447") into the current Japanese wording, using the
// order and fill they reference. Notices whose order is gone are left as is.
func (s *Service) RewriteLegacyNotices(ctx context.Context) (int, error) {
	notices, err := s.Store.LegacyExecutionNotices(ctx, 5000)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, notice := range notices {
		orderID, _ := notice.Data["orderId"].(string)
		fillID, _ := notice.Data["fillId"].(string)
		if orderID == "" {
			continue
		}
		o, err := s.Store.Order(ctx, orderID)
		if err != nil {
			continue
		}
		fills, err := s.Store.Fills(ctx, o.AccountID, o.ID, 50)
		if err != nil {
			continue
		}
		for _, f := range fills {
			if fillID != "" && f.ID != fillID {
				continue
			}
			name := s.instrumentLabel(ctx, o.InstrumentID, o.Symbol)
			title := name + " " + tradeVerb(o) + "が約定しました"
			body := fmt.Sprintf("%s %s @ %s", o.Symbol, displayQuantity(f.Quantity), displayPrice(f.Price, f.Currency))
			if err := s.Store.RewordNotice(ctx, notice.ID, title, body); err == nil {
				n++
			}
			break
		}
	}
	return n, nil
}
