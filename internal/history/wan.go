package history

import "context"

// WANObservations returns only the nearest recorded inbound timestamps.
// A quiet period in the access log alone cannot establish an outage.
func (s *Store) WANObservations(ctx context.Context, start, end int64) (int64, int64, error) {
	const window = 300000
	var before, after int64
	err := s.db.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT ts FROM events WHERE kind='wan' AND ts>=? AND ts<? ORDER BY ts DESC LIMIT 1),0),
 COALESCE((SELECT ts FROM events WHERE kind='wan' AND ?>0 AND ts>=? AND ts<? ORDER BY ts ASC LIMIT 1),0)`,
		start-window, start, end, end, end+window).Scan(&before, &after)
	return before, after, err
}
