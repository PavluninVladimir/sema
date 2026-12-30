package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Отложенное не висит в счётчике и возвращается по сроку: иначе кнопка
// «Отложить» была бы вежливым синонимом «Прочитано».
func TestPostponedReturnsByDue(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	id, err := e.Notify(&store.Notification{Key: "проба:1", Source: "core", Level: "alert",
		Title: "Обновить сервер", Summary: "вышло обновление"})
	if err != nil {
		t.Fatal(err)
	}
	if n := e.NotifyCounter(); n != 1 {
		t.Fatalf("открытая запись должна считаться: %d", n)
	}
	when, err := e.SnoozeNotify(id, "завтра")
	if err != nil {
		t.Fatal(err)
	}
	if !when.After(time.Now()) {
		t.Fatalf("отложено в прошлое: %s", when)
	}
	if n := e.NotifyCounter(); n != 0 {
		t.Errorf("отложенное не должно висеть в счётчике: %d", n)
	}
	got, ok := st.Notification(id)
	if !ok || got.State != store.NotifyOpen {
		t.Fatalf("запись должна остаться открытой: %+v", got)
	}
	if got.Level == "alert" {
		t.Error("тревогу надо опустить, иначе «Сроки» её не поднимут обратно")
	}
	if got.Summary != "вышло обновление" {
		t.Errorf("итог переписывать нельзя: %q", got.Summary)
	}

	// срок наступил — задача «Сроки» поднимает обратно
	if err := st.SnoozeNotification(id, time.Now().Add(-time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	e.notifyDuePass(t.Context())
	got, _ = st.Notification(id)
	if got.Level != "alert" {
		t.Errorf("по сроку запись должна вернуться тревогой, а не %q", got.Level)
	}
	if n := e.NotifyCounter(); n != 1 {
		t.Errorf("вернувшееся снова считается: %d", n)
	}
}

// Срок в прошлом — отказ, а не тихое «отложил на вчера».
func TestPostponeInPastCannot(t *testing.T) {
	e, _ := newTestEngine(t, "", nil)
	id, _ := e.Notify(&store.Notification{Key: "проба:2", Source: "core", Level: "info", Title: "Что-то"})
	if _, err := e.SnoozeNotify(id, "вчера"); err == nil {
		t.Error("отложить в прошлое должно быть отказом")
	}
}

// Пока канал дописывает результат доставки, пользователь уже может нажать
// «Отложить». Ни один из двух писателей не должен терять своё изменение.
func TestSnoozeDuringDelivery(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	id, err := e.Notify(&store.Notification{Key: "fixture:delivery", Source: "core", Level: "alert", Title: "Обычная запись"})
	if err != nil {
		t.Fatal(err)
	}
	fire := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	if err := st.SavePersonalTask(store.PersonalTask{ID: "TEST", Title: "Тест", NewSignal: &store.PersonalSignal{At: fire.Unix(), Mode: "system", Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	snooze := func(notification int64, until time.Time, channel string) *store.Notification {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			st.MarkDelivered(notification, channel, "")
		}()
		err := st.SnoozeNotification(notification, until.Format(time.RFC3339))
		<-done
		if err != nil {
			t.Fatalf("запись %d: %v", notification, err)
		}
		got, ok := st.Notification(notification)
		if !ok || got.DeliveredTo()[channel] == "" {
			t.Fatal("утрачена отметка доставки")
		}
		return got
	}
	for i := range 12 {
		_, n, err := st.FireSignal(fire)
		if err != nil || n == nil {
			t.Fatalf("срабатывание: %v, %v", n, err)
		}
		until := fire.Add(time.Hour)
		got := snooze(id, until, fmt.Sprintf("fixture-%d", i))
		if got.Level != "warn" || got.RemindAt != until.Format(time.RFC3339) {
			t.Fatal("обычная запись не отложена")
		}
		moved := snooze(n.ID, until, "fixture")
		if next, err := st.NextSignal(t.Context()); err != nil || next != until.Unix() || moved.State == store.NotifyOpen {
			t.Fatalf("повтор сигнала %d: %v", next, err)
		}
		fire = until
	}
}
