package store

import (
	"context"
	"strings"
	"testing"
)

func TestPersonalAgentChannel(t *testing.T) {
	a, b, _ := linked(t)
	ctx := context.Background()
	ida, idb := node(t, a).ID, node(t, b).ID
	fedCheck(t, a.s.SavePersonalTask(PersonalTask{ID: "first", Title: "План на завтра", Details: strings.Repeat("заметка ", 7000)}))
	fedCheck(t, a.SetPersonalChannel(idb, true))
	if a.PushPersonal(ctx, idb) == nil {
		t.Fatal("нет согласия второго участника")
	}
	fedCheck(t, b.SetPersonalChannel(ida, true))
	fedCheck(t, a.PushPersonal(ctx, idb))
	fedCheck(t, a.PushPersonal(ctx, idb))
	got, e := b.s.PersonalTask("first")
	fedCheck(t, e)
	if got.Title != "План на завтра" || len(got.Details) == 0 {
		t.Fatal("неполная запись")
	}
	got.Title = "Ответ с телефона"
	fedCheck(t, b.s.SavePersonalTask(got))
	b.Online = func(string) bool { return false }
	if b.PushPersonal(ctx, ida) == nil {
		t.Fatal("отправка без агента")
	}
	b.Online = func(string) bool { return true }
	fedCheck(t, b.PushPersonal(ctx, ida))
	task, e := a.s.PersonalTask("first")
	fedCheck(t, e)
	if task.Title != got.Title {
		t.Fatal("изменение не вернулось")
	}
	fedCheck(t, b.SetPersonalChannel(ida, false))
	if a.PushPersonal(ctx, idb) == nil {
		t.Fatal("принято после отключения")
	}
	fedCheck(t, a.Revoke(idb))
	if _, on := a.PersonalChannel(idb); on {
		t.Fatal("согласие осталось после отзыва")
	}
}
