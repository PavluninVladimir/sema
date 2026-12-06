package store

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// «История» уведомлений читается по индексу, а не сортировкой всей таблицы
// (ux-audit-fixes 9.2); заменённые записи в неё не попадают и уходят
// уборкой по сроку вместе с закрытыми.
func TestClosedNotificationsUseIndex(t *testing.T) {
	st := openTestStore(t)
	for i := 0; i < 300; i++ {
		id, err := st.PutNotification(&Notification{Key: fmt.Sprintf("k:%d", i%40), Source: "core", Level: "info", Title: fmt.Sprintf("запись %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			_ = st.SetNotificationState(id, NotifyDone, "человек")
		}
	}
	plan := strings.Join(queryPlan(t, st, sqlClosedNotifications, 50), " | ")
	if !strings.Contains(plan, "idx_notifications_history") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("«История» читается мимо индекса: %s", plan)
	}
	closed, err := st.ClosedNotifications(500)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range closed {
		if n.State == NotifyReplaced {
			t.Fatalf("заменённая запись в «Истории»: %+v", n)
		}
	}
	// уборка по сроку уносит и заменённые
	if n := st.PurgeNotifications(time.Now().Add(time.Hour).Format(time.RFC3339)); n == 0 {
		t.Fatal("уборка ничего не убрала")
	}
	var left int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE state = 'replaced'`).Scan(&left)
	if left != 0 {
		t.Errorf("заменённых осталось %d", left)
	}
}
