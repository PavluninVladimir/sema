package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Вид записи на двенадцати типовых записях ядра (ux-audit-fixes 7.1).
func TestNotifyKindOfTypicalRecords(t *testing.T) {
	soon := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	cases := []struct {
		name string
		n    store.Notification
		want string
	}{
		{"команда на подтверждении", store.Notification{Key: "ssh:1", Level: "warn",
			Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh"}, {Kind: "core", Op: "reject_ssh"}}}, store.NotifyKindDecide},
		{"сменился отпечаток", store.Notification{Key: "fp:vpn", Level: "alert",
			Actions: []store.NotifyAction{{Kind: "core", Op: "accept_fp"}}}, store.NotifyKindDecide},
		{"права модуля", store.Notification{Key: "grants:x", Level: "info",
			Actions: []store.NotifyAction{{Kind: "core", Op: "grant_module"}}}, store.NotifyKindDecide},
		{"скилл на согласие", store.Notification{Key: "skill:3", Level: "info",
			Actions: []store.NotifyAction{{Kind: "core", Op: "decide_skill"}}}, store.NotifyKindDecide},
		{"кнопка модуля", store.Notification{Key: "m:1", Source: "module:x", Level: "info",
			Actions: []store.NotifyAction{{Kind: "module", Fn: "ok"}}}, store.NotifyKindDecide},
		{"счёт со сроком", store.Notification{Key: "дело:a:b", Source: "mail", Level: "warn", Due: soon,
			Actions: []store.NotifyAction{{Kind: "goto"}, {Kind: "done"}}}, store.NotifyKindDo},
		{"письмо ждёт ответа", store.Notification{Key: "noreply:a@b.c", Source: "mail", Level: "ok", Due: soon}, store.NotifyKindDo},
		{"кончаются деньги у провайдера", store.Notification{Key: "balance:deepseek", Level: "warn",
			Actions: []store.NotifyAction{{Kind: "goto"}, {Kind: "dismiss"}}}, store.NotifyKindDo},
		{"бюджет исчерпан, «Готово» ничего не решает", store.Notification{Key: "budget:chat:1", Level: "warn",
			Actions: []store.NotifyAction{{Kind: "goto"}, {Kind: "core", Op: "reset_budget"}}}, store.NotifyKindDo},
		{"тревога без кнопки решения", store.Notification{Key: "auto:vpn", Level: "alert",
			Actions: []store.NotifyAction{{Kind: "dismiss"}}}, store.NotifyKindDo},
		{"агент подключился", store.Notification{Key: "agent:mac", Level: "info",
			Actions: []store.NotifyAction{{Kind: "dismiss"}}}, store.NotifyKindKnow},
		{"отчёт ночной смены", store.Notification{Key: "night:vpn", Level: "warn"}, store.NotifyKindKnow},
	}
	for _, c := range cases {
		if got := store.NotifyKindOf(&c.n); got != c.want {
			t.Errorf("%s: вид %q, ждали %q", c.name, got, c.want)
		}
	}
}

// Счётчик «Ждут вас» — решения и наступившие дела: пять «знать» и два
// «решить» дают 2 (7.2); дело со сроком в будущем и отложенное не
// считаются.
func TestNotifyCounterCountsOnlyWaiting(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	put := func(n *store.Notification) {
		if _, err := st.PutNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		put(&store.Notification{Key: "night:" + string(rune('a'+i)), Title: "Отчёт", Level: "warn"})
	}
	for i := 0; i < 2; i++ {
		put(&store.Notification{Key: "ssh:" + string(rune('a'+i)), Title: "Команда", Level: "warn",
			Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh"}}})
	}
	if got := e.NotifyCounter(); got != 2 {
		t.Fatalf("счётчик %d, ждали 2", got)
	}
	put(&store.Notification{Key: "дело:x", Title: "Счёт", Level: "warn", Source: "mail",
		Due: time.Now().Add(72 * time.Hour).Format(time.RFC3339)})
	if got := e.NotifyCounter(); got != 2 {
		t.Errorf("дело со сроком через три дня посчитано: %d", got)
	}
	put(&store.Notification{Key: "дело:y", Title: "Счёт", Level: "warn", Source: "mail",
		Due: time.Now().Add(-time.Hour).Format(time.RFC3339)})
	if got := e.NotifyCounter(); got != 3 {
		t.Errorf("наступившее дело не посчитано: %d", got)
	}
	n, _ := st.OpenNotificationByKey("ssh:a")
	if err := st.SnoozeNotification(n.ID, time.Now().Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got := e.NotifyCounter(); got != 2 {
		t.Errorf("отложенное посчитано: %d", got)
	}
	_ = st.SetSetting(NotifyCounterAllKey, "1")
	if got := e.NotifyCounter(); got != 8 {
		t.Errorf("«всё открытое»: %d, ждали 8", got)
	}
}

// «Не показывать такие» у почтовой записи глушит отправителя: следующее
// письмо того же адреса запись не поднимает; «Вернуть» снимает и тишину
// (7.4, 7.5). У решения кнопки нет.
func TestNotifyMuteLikeAndUndo(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	rule := &store.NotifyRule{ID: "people", Title: "От людей без ответа", Kind: "noreply", Days: 2}
	p := func(from string) map[string]any {
		return map[string]any{"from": from, "date": time.Now().Format(time.RFC3339), "account": "проба"}
	}
	open := store.NotifyAction{Label: "Открыть письмо", Kind: "goto"}
	drop := store.NotifyAction{Label: "Скрыть", Kind: "dismiss"}
	e.noReplyNotify(p("boss@example.com"), 1, rule, "Босс", "Отчёт", open, drop)
	n, ok := st.OpenNotificationByKey("noreply:boss@example.com")
	if !ok {
		t.Fatal("запись «ждёт ответа» не завелась")
	}
	if err := e.NotifyMuteLike(n.ID, "человек"); err != nil {
		t.Fatal(err)
	}
	if !st.NotifyMuted("sender:boss@example.com") {
		t.Fatal("отправитель не заглушён")
	}
	// следующее письмо того же отправителя записи не поднимает
	e.noReplyNotify(p("Boss@example.com"), 2, rule, "Босс", "Ещё отчёт", open, drop)
	if _, ok := st.OpenNotificationByKey("noreply:boss@example.com"); ok {
		t.Fatal("письмо заглушённого отправителя подняло запись")
	}
	if err := e.NotifyUndo(n.ID); err != nil {
		t.Fatal(err)
	}
	if st.NotifyMuted("sender:boss@example.com") {
		t.Error("«Вернуть» не снял тишину")
	}
	if back, _ := st.Notification(n.ID); back.State != store.NotifyOpen {
		t.Errorf("«Вернуть» не открыл запись: %s", back.State)
	}
	// ключ ядра: тишина по ключу, новая запись с ним не заводится
	if _, err := e.Notify(&store.Notification{Key: "agent:mac", Title: "Агент «mac» подключился", Level: "info"}); err != nil {
		t.Fatal(err)
	}
	a, _ := st.OpenNotificationByKey("agent:mac")
	if err := e.NotifyMuteLike(a.ID, "человек"); err != nil {
		t.Fatal(err)
	}
	if id, _ := e.Notify(&store.Notification{Key: "agent:mac", Title: "Агент «mac» подключился", Level: "info"}); id != 0 {
		t.Error("заглушённый ключ снова завёл запись")
	}
	// решение не глушится
	d, _ := e.Notify(&store.Notification{Key: "ssh:9", Title: "vpn · apt upgrade", Level: "warn",
		Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh"}}})
	if err := e.NotifyMuteLike(d, "человек"); err == nil {
		t.Error("решение заглушено")
	}
}

// Два письма одного адреса — одна запись «…: 2 письма ждут ответа» (7.6);
// письмо от своего адреса или псевдонима записи не заводит (7.7).
func TestNoReplyGroupsAndSkipsOwnAddresses(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	rule := &store.NotifyRule{ID: "people", Title: "От людей без ответа", Kind: "noreply", Days: 2}
	p := func(from string) map[string]any {
		return map[string]any{"from": from, "date": time.Now().Format(time.RFC3339), "account": "проба"}
	}
	open := store.NotifyAction{Kind: "goto"}
	drop := store.NotifyAction{Kind: "dismiss"}
	e.noReplyNotify(p("Partner@Example.com"), 1, rule, "Партнёр", "Договор", open, drop)
	e.noReplyNotify(p("partner@example.com"), 2, rule, "Партнёр", "Счёт", open, drop)
	e.noReplyNotify(p("partner@example.com"), 2, rule, "Партнёр", "Счёт", open, drop) // то же письмо
	n, ok := st.OpenNotificationByKey("noreply:partner@example.com")
	if !ok {
		t.Fatal("записи нет")
	}
	if n.Title != "Партнёр: 2 письма ждут ответа" {
		t.Errorf("заголовок %q", n.Title)
	}
	open1, _ := st.Notifications(true, 50)
	if len(open1) != 1 {
		t.Errorf("открытых записей %d, ждали одну", len(open1))
	}
	_ = st.SetSetting(OwnAliasesKey, "me@example.org, old.me@gmail.com")
	for _, own := range []string{"me@example.org", "ME+news@example.org", "oldme@googlemail.com"} {
		e.noReplyNotify(p(own), 7, rule, "Я", "Заметка", open, drop)
		if _, ok := st.OpenNotificationByKey("noreply:" + strings.ToLower(own)); ok {
			t.Errorf("письмо от своего адреса %s подняло запись", own)
		}
	}
}

// Заголовки записей ядра — предмет первым и без жаргона (7.9): не
// начинаются с глагола в повелительном наклонении или неопределённой
// форме и не говорят «свёртка», «сессии», «застряла».
func TestCoreNotificationTitlesSubjectFirst(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	api, _ := filepath.Glob("../api/*.go")
	title := regexp.MustCompile(`Title:\s+"([^"]*)"`)
	verb := regexp.MustCompile(`^[А-ЯЁ][а-яё]*(ть|ться|ите|йте|ись)\b`)
	for _, f := range append(files, api...) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "Notification{") {
				continue
			}
			for j := i; j < len(lines) && j < i+8; j++ {
				m := title.FindStringSubmatch(lines[j])
				if m == nil {
					continue
				}
				low := strings.ToLower(m[1])
				first := strings.Fields(m[1] + " ")
				if verb.MatchString(m[1]) && len(first) > 0 && first[0] != "Есть" {
					t.Errorf("%s:%d: заголовок начинается с глагола: %q", f, j+1, m[1])
				}
				for _, bad := range []string{"свёртк", "сесси", "застрял"} {
					if strings.Contains(low, bad) {
						t.Errorf("%s:%d: жаргон «%s» в заголовке %q", f, j+1, bad, m[1])
					}
				}
				break
			}
		}
	}
}

func TestCanonMailbox(t *testing.T) {
	for in, want := range map[string]string{
		"Vasya.Pupkin+shop@GoogleMail.com": "vasyapupkin@gmail.com",
		"Ivan <ivan-ivanov@ya.ru>":         "ivan.ivanov@yandex.ru",
		"not-an-address":                   "",
	} {
		if got := canonMailbox(in); got != want {
			t.Errorf("%q → %q, ждали %q", in, got, want)
		}
	}
}

// Пуш — две строки записи: что и почему вам (7.13). Почему — имя правила,
// а не текст письма.
func TestPushIsWhatAndWhy(t *testing.T) {
	e, _ := newTestEngine(t, "тест", nil)
	n := &store.Notification{ID: 7, Key: "дело:x", Source: "core", Title: "Счёт за свет · 1 200 ₽", Level: "warn",
		Summary: "срок 10 декабря · от Мосэнерго",
		Fields:  []store.NotifyField{{Label: "Сумма", Value: "1 200 ₽"}, {Label: "Правило", Value: "Счета и чеки"}}}
	p := e.pushPayload(n)
	if p.Title != n.Title || p.Body != "по правилу «Счета и чеки»" {
		t.Fatalf("пуш: %+v", p)
	}
	// без правила — итог записи, как раньше
	plain := &store.Notification{ID: 8, Title: "Сервер srv-bots: место кончается", Summary: "свободно 4%", Level: "warn"}
	if p := e.pushPayload(plain); p.Body != "свободно 4%" {
		t.Fatalf("пуш без правила: %+v", p)
	}
}
