package engine

import (
	"context"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Порог «уносить в спам самому» (ux-audit-fixes 8.5): выключен — решает
// человек; выше порога — Сёма; письмо со счётом — всегда человек.
func TestSpamAutoAbove(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	m := &store.Message{Account: "проба", FromAddr: "promo@x.ru", Subject: "Подарок внутри", Status: store.StatusPending, Confidence: 0.97}
	if why := e.spamAutoWhy(m); why != "" {
		t.Fatalf("порог выключен, а Сёма решил сам: %q", why)
	}
	if err := st.SetSetting(spamAutoAboveDef.Key, "95"); err != nil {
		t.Fatal(err)
	}
	if why := e.spamAutoWhy(m); why == "" {
		t.Fatal("уверенность 97 % при пороге 95 %, а решать оставлено человеку")
	}
	low := &store.Message{Account: "проба", FromAddr: "promo@x.ru", Subject: "Подарок", Status: store.StatusPending, Confidence: 0.9}
	if why := e.spamAutoWhy(low); why != "" {
		t.Errorf("90 %% ниже порога, а Сёма решил сам: %q", why)
	}
	bill := &store.Message{Account: "проба", FromAddr: "promo@x.ru", Subject: "Счёт на оплату № 12, к оплате 1 200 ₽",
		Snippet: "Сумма к оплате 1 200 ₽", Status: store.StatusPending, Confidence: 0.99}
	if why := e.spamAutoWhy(bill); why != "" || bill.Status != store.StatusPending {
		t.Errorf("письмо со счётом унесено без человека: %q", why)
	}
}

// Порог «Сёма решает сам» для ждущих записей памяти: уверенное «оставить»
// принимается, неуверенное ждёт человека и второй раз не спрашивается.
func TestMemoryPendingAutoAbove(t *testing.T) {
	fake := &fakeProvider{answer: `{"verdict": "keep", "why": "пригодится", "sure": 95}`}
	e, st := newTestEngine(t, "тестовая", fake)
	roles := e.Roles()
	for i := range roles {
		if roles[i].Name == RoleMemory {
			roles[i].Model, roles[i].Spare, roles[i].Timeout = "тестовая", roleNoneName, 30
		}
	}
	if err := e.SaveRoles(roles); err != nil {
		t.Fatal(err)
	}
	// область открыта наружу: тестовая модель не доверенная, а закрытое
	// уходит только доверенной
	if err := st.SaveMemoryArea(&store.MemoryArea{Name: "проба", Title: "Проба", Outbound: true, Confirm: store.ConfirmAsk}); err != nil {
		t.Fatal(err)
	}
	id, err := st.SaveMemory(&store.Memory{Kind: store.MemFact, Area: "проба", Text: "сборка — make build", Status: store.MemPending})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e.reviewMemories(ctx)
	if fake.calls != 0 {
		t.Fatalf("порог выключен, а модель спросили про ждущую запись: %d", fake.calls)
	}
	if err := e.SetMemoryReviewAutoAbove(90); err != nil {
		t.Fatal(err)
	}
	e.reviewMemories(ctx)
	if m, _ := st.MemoryByID(id); m == nil || m.Status == store.MemPending {
		t.Fatalf("уверенное «оставить» не принято (модель звали %d раз): %+v", fake.calls, m)
	}
	// неуверенное — ждёт человека, повторно не спрашивается
	fake.answer = `{"verdict": "forget", "why": "похоже на мусор", "sure": 60}`
	id2, _ := st.SaveMemory(&store.Memory{Kind: store.MemFact, Area: "проба", Text: "что-то сиюминутное", Status: store.MemPending})
	e.reviewMemories(ctx)
	calls := fake.calls
	e.reviewMemories(ctx)
	if m, _ := st.MemoryByID(id2); m == nil || m.Status != store.MemPending {
		t.Fatalf("неуверенное решение исполнено без человека: %+v", m)
	}
	if fake.calls != calls {
		t.Errorf("ждущую запись спрашивают второй раз")
	}
	if err := e.SetMemoryReviewAutoAbove(101); err == nil {
		t.Error("порог 101 %% принят")
	}
}
