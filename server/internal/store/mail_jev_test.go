package store

import (
	"testing"
	"time"
)

func TestJevReservationSurvivesTimeout(t *testing.T) {
	st := testStore(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	check := func(ref string, want bool) {
		t.Helper()
		ok, err := st.ReserveJevAttempt(ref, now, now.Add(time.Second), 100, 200, 1)
		if err != nil || ok != want {
			t.Fatalf("резерв %q: %t, %v; ожидалось %t", ref, ok, err, want)
		}
	}
	check("первое", true)
	check("параллельное", false)
	if err := st.FinishJevAttempt("первое", "ошибка", 0, time.Second, 100); err != nil {
		t.Fatal(err)
	}
	check("первое", false)
	check("второе", true)
	if err := st.FinishJevAttempt("второе", "спам", 0.99, time.Millisecond, 20); err != nil {
		t.Fatal(err)
	}
	check("лимит", false)
	now = now.Add(24 * time.Hour)
	check("первое", false)
	check("новый день", true)
}
