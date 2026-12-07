package store

import "time"

const mailJevSchema = `
CREATE TABLE IF NOT EXISTS mail_jev_attempts (
    ref TEXT PRIMARY KEY,
    day INTEGER NOT NULL,
    active_until_ms INTEGER NOT NULL,
    reserved_micros INTEGER NOT NULL,
    cost_micros INTEGER,
    elapsed_ms INTEGER,
    outcome TEXT,
    confidence REAL,
    baseline TEXT
);
CREATE INDEX IF NOT EXISTS mail_jev_attempt_day ON mail_jev_attempts(day);
CREATE INDEX IF NOT EXISTS mail_jev_attempt_active ON mail_jev_attempts(active_until_ms)
WHERE outcome IS NULL;
`

// ReserveJevAttempt проверяет бюджет, параллельность и повторы одним запросом.
func (s *Store) ReserveJevAttempt(ref string, now, deadline time.Time, reserve, budget int64, parallel int) (bool, error) {
	day := now.Unix() / 86400
	res, err := s.db.Exec(`
INSERT INTO mail_jev_attempts (ref, day, active_until_ms, reserved_micros)
SELECT ?, ?, ?, ?
WHERE (SELECT COALESCE(SUM(reserved_micros), 0) FROM mail_jev_attempts WHERE day = ?) <= ?
  AND (SELECT COUNT(*) FROM mail_jev_attempts WHERE outcome IS NULL AND active_until_ms >= ?) < ?
ON CONFLICT(ref) DO NOTHING`, ref, day, deadline.UnixMilli(), reserve, day, budget-reserve, now.UnixMilli(), parallel)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) ReleaseJevAttempt(ref string) error {
	_, err := s.db.Exec("DELETE FROM mail_jev_attempts WHERE ref = ? AND outcome IS NULL", ref)
	return err
}

func (s *Store) FinishJevAttempt(ref, outcome string, confidence float64, elapsed time.Duration, cost int64) error {
	_, err := s.db.Exec(`UPDATE mail_jev_attempts SET outcome = ?, confidence = ?, elapsed_ms = ?, cost_micros = ?,
reserved_micros = MAX(reserved_micros, ?)
WHERE ref = ? AND outcome IS NULL`, outcome, confidence, elapsed.Milliseconds(), cost, cost, ref)
	return err
}

func (s *Store) RecordMailJevBaseline(ref, baseline string) error {
	_, err := s.db.Exec("UPDATE mail_jev_attempts SET baseline = ? WHERE ref = ?", baseline, ref)
	return err
}

// SetMailVerdictIfUnchanged применяет результат только к состоянию, с которого начали.
func (s *Store) SetMailVerdictIfUnchanged(previous *Message, status, reason string, confidence float64) (bool, error) {
	res, err := s.db.Exec(`UPDATE messages SET status = ?, reason = ?, confidence = ?
WHERE id = ? AND status = ? AND reason = ? AND confidence = ?`, status, reason, confidence,
		previous.ID, previous.Status, previous.Reason, previous.Confidence)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if n == 1 {
		s.touch(ScreenInbox)
	}
	return n == 1, err
}
