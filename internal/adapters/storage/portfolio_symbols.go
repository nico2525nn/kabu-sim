package storage

import "context"

// PortfolioSymbols is the set of observations that can change this user's
// account valuations. USD cash and securities also depend on USD/JPY.
func (s *Store) PortfolioSymbols(ctx context.Context, userID string) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `WITH positions AS (
		SELECT h.instrument_id, h.currency FROM holdings h JOIN accounts a ON a.id=h.account_id WHERE a.user_id=?
		UNION
		SELECT p.instrument_id, p.currency FROM margin_positions p JOIN accounts a ON a.id=p.account_id WHERE a.user_id=? AND p.status='OPEN'
	)
	SELECT instrument_id FROM positions
	UNION
	SELECT 'FX:USDJPY' WHERE EXISTS (SELECT 1 FROM positions WHERE currency='USD')
		OR EXISTS (SELECT 1 FROM cash_balances c JOIN accounts a ON a.id=c.account_id WHERE a.user_id=? AND c.currency='USD' AND c.amount<>'0')`, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	symbols := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		symbols[id] = true
	}
	return symbols, rows.Err()
}
