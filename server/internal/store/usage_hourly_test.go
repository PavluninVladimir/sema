package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUsageHourlyMigratesAndTracksWritesAndDeletes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// База предыдущего выпуска с исходным журналом и без сводки.
	for _, q := range []string{
		`DROP TRIGGER usage_hourly_insert`,
		`DROP TRIGGER usage_hourly_delete`,
		`DROP TABLE usage_hourly`,
	} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.FixedZone("local", 4*60*60))
	add := func(minute, cost int, kind, currency string, ok bool) {
		t.Helper()
		err := st.AddUsage(&UsageRow{At: now.Add(time.Duration(minute) * time.Minute), Consumer: "core:archive",
			Kind: kind, Currency: currency, Cost: float64(cost), Seconds: float64(cost) / 2,
			TokensIn: cost, TokensOut: cost, Cached: cost, Estimated: !ok, OK: ok})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(5, 1, "run", "", true)
	add(40, 2, "run", "", true)
	add(70, 4, "run", "RUB", false)
	add(80, 8, "run", "USD", true)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	since := now.Add(30 * time.Minute)
	check := func(kind, currency string, calls, fails, cost int, lastMinute int) {
		t.Helper()
		rows, err := st.usageBy("consumer", since, kind)
		if err != nil || len(rows) != 1 {
			t.Fatalf("сводка %q: %v, %v", kind, rows, err)
		}
		u := rows[0]
		if u.Calls != calls || u.Fails != fails || u.Cached != cost || u.TokensIn != cost || u.TokensOut != cost ||
			u.Estimated != (fails > 0) || u.Cost != float64(cost) || u.Seconds != float64(cost)/2 || u.Currency != currency ||
			!u.LastAt.Equal(now.Add(time.Duration(lastMinute)*time.Minute)) {
			t.Fatalf("итог %q: %+v", kind, u)
		}
	}
	check("", "USD", 3, 1, 14, 80)
	add(125, 16, "llm", "RUB", true)
	check("", "USD", 4, 1, 30, 125)
	check("llm", "RUB", 1, 0, 16, 125)

	if _, err := st.db.Exec(`DELETE FROM usage WHERE at = ?`, now.Add(80*time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	check("run", "RUB", 2, 1, 6, 70)
	if _, err := st.db.Exec(`DELETE FROM usage WHERE at >= ?`, now.Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	check("", "", 1, 0, 2, 40)
}
