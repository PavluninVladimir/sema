package store

import "time"

// Час хранится как префикс исходного RFC3339. Сводка сохраняет сравнение
// времён, которое использует журнал, в том числе для записей старых версий.
const usageHourLength = len("2006-01-02T15")

const usageHourTotals = `COUNT(*), SUM(ok = 0), SUM(tokens_in), SUM(tokens_out),
	SUM(estimated), SUM(seconds), SUM(cost), MAX(currency), MAX(at), SUM(cached)`

func (s *Store) migrateUsageHourly() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE name = 'usage_hourly' AND type = 'table')`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit()
	}

	for _, q := range []string{
		`CREATE TABLE usage_hourly (
			hour TEXT NOT NULL, consumer TEXT NOT NULL, kind TEXT NOT NULL,
			calls INTEGER NOT NULL, fails INTEGER NOT NULL, tokens_in INTEGER NOT NULL, tokens_out INTEGER NOT NULL,
			estimates INTEGER NOT NULL, seconds REAL NOT NULL, cost REAL NOT NULL,
			currency TEXT NOT NULL, last_at TEXT NOT NULL, cached INTEGER NOT NULL,
			PRIMARY KEY (hour, consumer, kind)
		) WITHOUT ROWID`,
		`INSERT INTO usage_hourly
			SELECT substr(at, 1, 13), consumer, kind, ` + usageHourTotals + `
			FROM usage GROUP BY 1, 2, 3`,
		`CREATE TRIGGER usage_hourly_insert AFTER INSERT ON usage BEGIN
			INSERT INTO usage_hourly
				VALUES (substr(NEW.at, 1, 13), NEW.consumer, NEW.kind, 1, NEW.ok = 0, NEW.tokens_in, NEW.tokens_out,
					NEW.estimated, NEW.seconds, NEW.cost, NEW.currency, NEW.at, NEW.cached)
				ON CONFLICT (hour, consumer, kind) DO UPDATE SET
					calls = calls + 1,
					fails = fails + excluded.fails,
					tokens_in = tokens_in + excluded.tokens_in,
					tokens_out = tokens_out + excluded.tokens_out,
					estimates = estimates + excluded.estimates,
					seconds = seconds + excluded.seconds,
					cost = cost + excluded.cost,
					currency = MAX(currency, excluded.currency),
					last_at = MAX(last_at, excluded.last_at),
					cached = cached + excluded.cached;
		END`,
		// Только удаление строки с максимальным временем или валютой требует
		// заглянуть в остаток её часа. Для пустого итога пересчитывать нечего.
		`CREATE TRIGGER usage_hourly_delete AFTER DELETE ON usage BEGIN
			DELETE FROM usage_hourly
				WHERE hour = substr(OLD.at, 1, 13) AND consumer = OLD.consumer AND kind = OLD.kind AND calls = 1;
			UPDATE usage_hourly SET
				calls = calls - 1,
				fails = fails - (OLD.ok = 0),
				tokens_in = tokens_in - OLD.tokens_in,
				tokens_out = tokens_out - OLD.tokens_out,
				estimates = estimates - OLD.estimated,
				seconds = seconds - OLD.seconds,
				cost = cost - OLD.cost,
				cached = cached - OLD.cached,
				currency = CASE WHEN currency <> '' AND currency = OLD.currency THEN
					(SELECT MAX(currency) FROM usage
						WHERE consumer = OLD.consumer AND kind = OLD.kind AND at >= hour AND at < hour || ';')
					ELSE currency END,
				last_at = CASE WHEN last_at = OLD.at THEN
					(SELECT MAX(at) FROM usage
						WHERE consumer = OLD.consumer AND kind = OLD.kind AND at >= hour AND at < hour || ';')
					ELSE last_at END
			WHERE hour = substr(OLD.at, 1, 13) AND consumer = OLD.consumer AND kind = OLD.kind;
		END`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) usageByConsumer(since time.Time, kind string) ([]*UsageSum, error) {
	after := since.Format(time.RFC3339)
	hour := after[:usageHourLength]
	// До ';' попадают все RFC3339-строки с предполагаемым часом: после
	// префикса часа у них стоит ':'. Для остальных часов читаем итоги.
	q := `WITH parts(consumer, calls, fails, tokens_in, tokens_out, estimates, seconds, cost, currency, last_at, cached) AS (
		SELECT consumer, calls, fails, tokens_in, tokens_out, estimates, seconds, cost, currency, last_at, cached
			FROM usage_hourly WHERE hour > ?`
	args := []any{hour}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` UNION ALL SELECT consumer, ` + usageHourTotals + ` FROM usage WHERE at >= ? AND at < ?`
	args = append(args, after, hour+";")
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` GROUP BY +consumer)
		SELECT consumer, SUM(calls), SUM(fails), SUM(tokens_in), SUM(tokens_out), SUM(estimates) > 0,
			SUM(seconds), SUM(cost), MAX(currency), MAX(last_at), SUM(cached)
		FROM parts GROUP BY consumer ORDER BY SUM(tokens_in) + SUM(tokens_out) DESC, SUM(calls) DESC`
	return s.usageSums(q, args...)
}
