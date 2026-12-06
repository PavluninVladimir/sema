package store

// Скорость экрана с живых заходов (ux-audit-fixes 9.6).
//
// Приборы в тестах меряют одну машину и один Chrome, а человек открывает
// Сёму с телефона через шлюз. Клиент сам меряет LCP, CLS, INP и «касание →
// экран» и шлёт пачкой; здесь — строки и счёт медианы с p75. В строке
// только группа экрана («chat», «settings:servers»), вид устройства и
// число: ни адреса, ни имени ящика, ни текста.

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// VitalSample — один замер.
type VitalSample struct {
	Screen string  // группа экрана
	Device string  // phone | desk
	Metric string  // lcp | cls | inp | tap
	Value  float64 // миллисекунды, у cls — доля
}

// VitalStat — итог одного показателя на одном виде устройств.
type VitalStat struct {
	Metric, Device string
	N              int
	Median, P75    float64
}

// VitalScreen — экран с самым долгим «касание → экран».
type VitalScreen struct {
	Screen, Device string
	N              int
	P75            float64
}

func (s *Store) migrateVitals() error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS web_vitals (
			id     INTEGER PRIMARY KEY AUTOINCREMENT,
			at     TEXT NOT NULL,
			screen TEXT NOT NULL,
			device TEXT NOT NULL,
			metric TEXT NOT NULL,
			value  REAL NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_web_vitals_at ON web_vitals(at)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("скорость экрана: %w", err)
		}
	}
	return nil
}

// AddVitals — пачка замеров одной записью.
func (s *Store) AddVitals(at time.Time, items []VitalSample) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stamp := at.UTC().Format(time.RFC3339)
	for _, v := range items {
		if _, err := tx.Exec(`INSERT INTO web_vitals (at, screen, device, metric, value) VALUES (?, ?, ?, ?, ?)`,
			stamp, v.Screen, v.Device, v.Metric, v.Value); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CountVitalsSince — сколько замеров пришло после since: предел притока.
func (s *Store) CountVitalsSince(since time.Time) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM web_vitals WHERE at >= ?`, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n
}

// PruneVitals — замеры старше срока уходят (срок — health.keep_days).
func (s *Store) PruneVitals(before time.Time) {
	_, _ = s.db.Exec(`DELETE FROM web_vitals WHERE at < ?`, before.UTC().Format(time.RFC3339))
}

// VitalStats — медиана и p75 каждого показателя по видам устройств.
func (s *Store) VitalStats(since time.Time) ([]VitalStat, error) {
	rows, err := s.db.Query(`SELECT metric, device, value FROM web_vitals WHERE at >= ? ORDER BY metric, device, value`,
		since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[[2]string][]float64{}
	for rows.Next() {
		var m, d string
		var v float64
		if err := rows.Scan(&m, &d, &v); err != nil {
			return nil, err
		}
		groups[[2]string{m, d}] = append(groups[[2]string{m, d}], v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []VitalStat
	for k, vs := range groups {
		out = append(out, VitalStat{Metric: k[0], Device: k[1], N: len(vs), Median: quantile(vs, 0.5), P75: quantile(vs, 0.75)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Metric != out[j].Metric {
			return out[i].Metric < out[j].Metric
		}
		return out[i].Device > out[j].Device // телефон раньше компьютера
	})
	return out, nil
}

// SlowestScreens — экраны с самым долгим p75 «касание → экран»; экран с
// одним-двумя замерами не в счёт — по ним ничего не видно.
func (s *Store) SlowestScreens(since time.Time, limit int) ([]VitalScreen, error) {
	rows, err := s.db.Query(`SELECT screen, device, value FROM web_vitals WHERE metric = 'tap' AND at >= ? ORDER BY screen, device, value`,
		since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[[2]string][]float64{}
	for rows.Next() {
		var sc, d string
		var v float64
		if err := rows.Scan(&sc, &d, &v); err != nil {
			return nil, err
		}
		groups[[2]string{sc, d}] = append(groups[[2]string{sc, d}], v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []VitalScreen
	for k, vs := range groups {
		if len(vs) < 3 {
			continue
		}
		out = append(out, VitalScreen{Screen: k[0], Device: k[1], N: len(vs), P75: quantile(vs, 0.75)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].P75 > out[j].P75 })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// quantile — значение доли q у отсортированного списка (ближайший ранг).
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// VitalTapScreens — сколько замеров «касание → экран» у каждого экрана.
func (s *Store) VitalTapScreens(since time.Time) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT screen, COUNT(*) FROM web_vitals WHERE metric = 'tap' AND at >= ? GROUP BY screen`,
		since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var sc string
		var n int
		if err := rows.Scan(&sc, &n); err != nil {
			return nil, err
		}
		out[sc] = n
	}
	return out, rows.Err()
}
