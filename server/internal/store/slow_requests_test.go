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

func TestSlowRequestClosurePersistsAndAllowsNewDelay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slow.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if err := st.AddSlowRequests([]SlowRequest{{At: old, Section: "inbox", TotalMS: 4797}}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.RecentSlowRequests(30)
	if err != nil || len(rows) != 1 {
		t.Fatalf("исходный замер: %v, %v", rows, err)
	}
	original := rows[0]
	if err := st.SaveSlowRequestCheck(original, 40); err != nil {
		t.Fatal(err)
	}
	if err := st.CloseSlowRequest(original); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSlowRequestCheck(original, 250); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSlowRequests([]SlowRequest{{At: time.Now(), Section: "inbox", TotalMS: 300}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err = st.RecentSlowRequests(30)
	if err != nil || len(rows) != 2 {
		t.Fatalf("замеры после перезапуска: %v, %v", rows, err)
	}
	if rows[0].ClosedAt != "" || rows[0].TotalMS != 300 {
		t.Errorf("новый долгий запрос унаследовал закрытие: %+v", rows[0])
	}
	if rows[1].ClosedAt == "" || rows[1].CheckedAt == "" || rows[1].CheckMS != 40 || rows[1].TotalMS != 4797 {
		t.Errorf("история изменилась: %+v", rows[1])
	}
}
