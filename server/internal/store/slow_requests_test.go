package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSlowRequestRetentionAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Truncate(time.Second)
	batch := []SlowRequest{{At: now.Add(-8 * 24 * time.Hour), Section: "files", TotalMS: 9999}}
	for i := range slowRequestMaxRows + 2 {
		batch = append(batch, SlowRequest{At: now, Section: "health", TotalMS: int64(100 + i)})
	}
	if err := st.AddSlowRequests(batch); err != nil {
		t.Fatal(err)
	}
	var rawCount int
	if err := st.db.QueryRow("SELECT COUNT(*) FROM slow_http_requests").Scan(&rawCount); err != nil || rawCount != slowRequestMaxRows {
		t.Fatalf("неверный предел хранения: %d, %v", rawCount, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows, err := reopened.RecentSlowRequests(slowRequestMaxRows + 1)
	if err != nil || len(rows) != slowRequestMaxRows || rows[0].TotalMS != int64(101+slowRequestMaxRows) ||
		rows[len(rows)-1].TotalMS != 102 || !rows[0].At.Equal(now) {
		t.Fatalf("история после перезапуска: %d строк, %v", len(rows), err)
	}
}
