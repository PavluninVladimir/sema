package engine

import (
	"context"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskNotifyCountTracksBackendAndCachesZero(t *testing.T) {
	desk, host, desktop, server := pairedControlEngines(t)
	desk.store.SetSourceDesk(true)
	if _, err := desk.store.PutNotification(&store.Notification{Title: "Локальный запрос", Level: "info", Source: "core"}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	want, calls := 3, 0
	desk.SetDeskNotifyCount(func(_ context.Context, peer string) (int, error) {
		if peer != server.ID {
			t.Fatalf("unexpected peer %q", peer)
		}
		calls++
		return want, nil
	})
	ask := func(method string, expected int) {
		t.Helper()
		value, err := desk.notifyAsk(ctx, desktopNotifyAgent, method, nil)
		if err != nil || value.(map[string]any)["ждут"] != expected {
			t.Fatalf("%s = %v, %v; want %d", method, value, err, expected)
		}
	}
	localCount, err := desk.store.DeskOpenAlertCount()
	if err != nil || localCount == 0 {
		t.Fatalf("local fixture count = %d, %v", localCount, err)
	}
	ask("счётчик", localCount)
	if err := host.AllowProfile(desktop.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := desk.SelectProfile(ctx, server.ID); err != nil {
		t.Fatal(err)
	}
	ask("лента", 3)
	ask("счётчик", 3)
	if calls != 1 {
		t.Fatalf("counter fetched %d times within TTL", calls)
	}
	want = 0
	desk.deskNotifyCount.mu.Lock()
	desk.deskNotifyCount.at = time.Time{}
	desk.deskNotifyCount.mu.Unlock()
	ask("счётчик", 0)
	ask("лента", 0)
	if calls != 2 {
		t.Fatalf("zero value not cached, %d fetches", calls)
	}
	desk.ProfileConnectionFailed(server.ID)
	fallback, err := desk.store.DeskOpenAlertCount()
	if err != nil || fallback == 0 {
		t.Fatalf("fallback fixture count = %d, %v", fallback, err)
	}
	ask("счётчик", fallback)
}
