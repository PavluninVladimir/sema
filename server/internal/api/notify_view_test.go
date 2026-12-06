package api

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Даты словами (ux-audit-fixes 7.8).
func TestHumanWhenAndDuePill(t *testing.T) {
	loc := time.FixedZone("MSK", 3*3600)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, loc) // суббота
	when := []struct {
		t    time.Time
		want string
	}{
		{time.Date(2026, 12, 5, 9, 59, 0, 0, loc), "сегодня в 9:59"},
		{time.Date(2026, 12, 4, 9, 59, 0, 0, loc), "вчера в 9:59"},
		{time.Date(2026, 12, 2, 10, 0, 0, 0, loc), "в среду в 10:00"},
		{time.Date(2026, 12, 6, 9, 0, 0, 0, loc), "завтра в 9:00"},
		{time.Date(2026, 12, 8, 9, 0, 0, 0, loc), "во вторник в 9:00"},
		{time.Date(2026, 11, 3, 9, 0, 0, 0, loc), "3 ноября"},
		{time.Date(2025, 12, 3, 9, 0, 0, 0, loc), "3 декабря 2025"},
	}
	for _, c := range when {
		if got := humanWhen(c.t, now); got != c.want {
			t.Errorf("humanWhen(%s) = %q, ждали %q", c.t.Format(time.RFC3339), got, c.want)
		}
	}
	due := []struct {
		t     time.Time
		text  string
		level string
	}{
		{time.Date(2026, 12, 4, 9, 0, 0, 0, loc), "просрочено на 1 день", LevelAlert},
		{time.Date(2026, 12, 1, 9, 0, 0, 0, loc), "просрочено на 4 дня", LevelAlert},
		{time.Date(2026, 12, 5, 11, 0, 0, 0, loc), "просрочено на 3 часа", LevelAlert},
		{time.Date(2026, 12, 5, 18, 0, 0, 0, loc), "сегодня до 18:00", LevelWarn},
		{time.Date(2026, 12, 6, 9, 0, 0, 0, loc), "завтра до 9:00", LevelInfo},
		{time.Date(2026, 12, 9, 9, 0, 0, 0, loc), "до среды", LevelInfo},
		{time.Date(2026, 12, 20, 9, 0, 0, 0, loc), "до 20 декабря", LevelInfo},
	}
	for _, c := range due {
		if got := duePill(c.t, now); got.Text != c.text || got.Level != c.level {
			t.Errorf("duePill(%s) = %+v, ждали %q/%s", c.t.Format(time.RFC3339), got, c.text, c.level)
		}
	}
}

// Анатомия строки (7.3): одна кнопка primary, причина в подписи, а не в
// раскрытии; срок капсулой; «Позже» — меню сроков, смахивание есть.
func TestNotifyRowAnatomy(t *testing.T) {
	s, st := testServer(t)
	due := time.Now().Add(-26 * time.Hour).Format(time.RFC3339)
	records := []*store.Notification{
		{Key: "дело:a", Source: "mail", Level: "warn", Title: "Счёт за свет · 1 200 ₽", Due: due,
			Fields:  []store.NotifyField{{Label: "Сумма", Value: "1 200 ₽"}, {Label: "Правило", Value: "Счета и чеки"}},
			Actions: []store.NotifyAction{{Label: "Открыть письмо", Kind: "goto", Screen: "msg:1"}, {Label: "Сделано", Kind: "done"}, {Label: "Не нужно", Kind: "dismiss"}}},
		{Key: "fp:vpn", Level: "alert", Title: "vpn: сменился ключ сервера", Summary: "ключ хоста другой",
			Actions: []store.NotifyAction{{Label: "Принять новый", Kind: "core", Op: "accept_fp"}, {Label: "Отклонить", Kind: "core", Op: "reject_fp"}}},
		{Key: "agent:mac", Level: "info", Title: "Агент «mac» подключился", Actions: []store.NotifyAction{{Label: "Понял", Kind: "dismiss"}}},
	}
	for _, n := range records {
		if _, err := st.PutNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]Component{}
	for _, c := range doc.Components {
		for _, r := range rowsOf(c.Children) {
			rows[r.Subtitle] = r
		}
	}
	for _, n := range records {
		r, ok := rows[n.Title]
		if !ok {
			t.Fatalf("строки %q нет", n.Title)
		}
		primary := 0
		var later *Action
		for i, a := range r.Actions {
			if a.Style == "primary" {
				primary++
			}
			if a.Label == "Позже" {
				later = &r.Actions[i]
			}
		}
		if primary > 1 {
			t.Errorf("%q: главных кнопок %d", n.Title, primary)
		}
		if later == nil || len(later.Options) != 3 || later.Options[0].Swipe != "right" {
			t.Errorf("%q: «Позже» без меню сроков: %+v", n.Title, later)
		}
		for _, p := range r.Props {
			if p.Label == "Правило" {
				t.Errorf("%q: правило спрятано в раскрытие", n.Title)
			}
		}
	}
	bill := rows["Счёт за свет · 1 200 ₽"]
	// почему — раньше источника и времени (впереди может стоять только
	// «не доставлено»: молчание важнее всего)
	why, src := strings.Index(bill.Caption, "по правилу «Счета и чеки»"), strings.Index(bill.Caption, "почта ·")
	if why < 0 || src < why {
		t.Errorf("почему — не в подписи или после источника: %q", bill.Caption)
	}
	if len(bill.Badges) == 0 || bill.Badges[0].Text != "просрочено на 1 день" || bill.Badges[0].Level != LevelAlert {
		t.Errorf("срок не капсулой: %+v", bill.Badges)
	}
	if fp := rows["vpn: сменился ключ сервера"]; len(fp.Badges) == 0 || fp.Badges[0].Text != "срочно" {
		t.Errorf("тревога без слова: %+v", fp.Badges)
	}
	var swipeLeft bool
	for _, a := range bill.Actions {
		swipeLeft = swipeLeft || (a.Label == "Готово" && a.Swipe == "left")
	}
	if !swipeLeft {
		t.Errorf("у «Готово» нет смахивания: %+v", bill.Actions)
	}
}

// Словарь (7.4): «Понял», «Принято к сведению», «Прочитано», «Ответил»,
// «Сделано», «Не нужно» не встречаются ни на экране, ни в коде ядра.
func TestNotifyVocabulary(t *testing.T) {
	banned := []string{"Понял", "Понятно", "Принято к сведению", "Прочитано", "Ответил", "Сделано", "Не нужно"}
	s, st := testServer(t)
	for i, label := range banned {
		kind := "done"
		if i%2 == 1 {
			kind = "dismiss"
		}
		if _, err := st.PutNotification(&store.Notification{Key: fmt.Sprintf("старое:%d", i), Level: "warn",
			Title: fmt.Sprintf("Старая запись %d", i), Actions: []store.NotifyAction{{Label: label, Kind: kind}}}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	var walk func([]Component)
	walk = func(cs []Component) {
		for _, c := range cs {
			for _, a := range append(append([]Action{}, c.Actions...), c.Menu...) {
				labels = append(labels, a.Label)
			}
			walk(c.Children)
		}
	}
	walk(doc.Components)
	for _, l := range labels {
		for _, b := range banned {
			if l == b {
				t.Errorf("на экране кнопка %q", l)
			}
		}
	}
	re := regexp.MustCompile(`Label: *"(` + strings.Join(banned, "|") + `)", *Kind: *"(done|dismiss|core)"|Kind: *"(done|dismiss)", *Label: *"(` + strings.Join(banned, "|") + `)"`)
	files, _ := filepath.Glob("../engine/*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := re.FindString(string(b)); m != "" {
			t.Errorf("%s: прежнее слово в действии уведомления: %s", f, m)
		}
	}
}

// Отмена вместо вопроса (7.5): после «Готово» на экране строка «Закрыто ·
// Вернуть», «Вернуть» открывает запись снова; «Не показывать такие»
// возвращается тем же действием.
func TestNotifyUndoAction(t *testing.T) {
	s, st := testServer(t)
	id, err := st.PutNotification(&store.Notification{Key: "agent:mac", Level: "info", Title: "Агент «mac» подключился"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.execute(actionRequest{Action: "notify_state", Target: fmt.Sprintf("%d~done", id)}); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	undo := findRow(doc, fmt.Sprintf("undo-%d", id))
	if undo == nil || len(undo.Actions) != 1 || undo.Actions[0].Action != "notify_undo" || undo.Actions[0].Label != "Вернуть" {
		t.Fatalf("строки «Закрыто · Вернуть» нет: %+v", undo)
	}
	if _, err := s.execute(actionRequest{Action: "notify_undo", Target: fmt.Sprint(id)}); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.Notification(id); n.State != store.NotifyOpen {
		t.Fatalf("«Вернуть» не открыл запись: %s", n.State)
	}
	if _, err := s.execute(actionRequest{Action: "notify_mute", Target: fmt.Sprint(id)}); err != nil {
		t.Fatal(err)
	}
	if !st.NotifyMuted("key:agent:mac") {
		t.Fatal("«Не показывать такие» не заглушил ключ")
	}
	if _, err := s.execute(actionRequest{Action: "notify_undo", Target: fmt.Sprint(id)}); err != nil {
		t.Fatal(err)
	}
	if st.NotifyMuted("key:agent:mac") {
		t.Error("«Вернуть» не снял тишину")
	}
	// закрытое командой не возвращается строкой отмены
	other, _ := st.PutNotification(&store.Notification{Key: "night:x", Level: "info", Title: "Отчёт"})
	_ = st.SetNotificationState(other, store.NotifyDone, "человек")
	doc, _ = s.buildScreen(notifyScreen, "", "", 0)
	if findRow(doc, fmt.Sprintf("undo-%d", other)) != nil {
		t.Error("строка отмены у закрытого не кнопкой экрана")
	}
}

// Главный чат (7.10): при 19 открытых записях карточек уведомлений нет,
// строка одна.
func TestMainChatHasOneWaitingLine(t *testing.T) {
	s, st := testServer(t)
	for i := 0; i < 19; i++ {
		n := &store.Notification{Key: fmt.Sprintf("k:%d", i), Level: "warn", Title: fmt.Sprintf("Запись %d", i)}
		switch i % 3 {
		case 0:
			n.Actions = []store.NotifyAction{{Kind: "core", Op: "approve_ssh", Label: "Выполнить"}}
		case 1:
			n.Key = fmt.Sprintf("balance:%d", i)
		}
		if _, err := st.PutNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := s.buildScreen("ask", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	lines, cards := 0, 0
	for _, c := range doc.Components {
		if c.ID == "waiting-line" {
			lines++
			if c.Subtitle != "7 решений и 6 дел ждут вас" {
				t.Errorf("строка: %q", c.Subtitle)
			}
		}
		if strings.HasPrefix(c.ID, "notify-") || strings.HasPrefix(c.Subtitle, "Запись ") {
			cards++
		}
	}
	if lines != 1 || cards != 0 {
		t.Errorf("строк %d, карточек %d", lines, cards)
	}
}

// Заглушённое видно в «Настройки → Уведомления → Что показывать» и
// возвращается оттуда кнопкой.
func TestMutesListedAndUnmuted(t *testing.T) {
	s, st := testServer(t)
	id, _ := st.PutNotification(&store.Notification{Key: "agent:mac", Level: "info", Title: "Агент «mac» подключился"})
	if _, err := s.execute(actionRequest{Action: "notify_mute", Target: fmt.Sprint(id)}); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreen(entityAddr(notifySettingsScreen, "", notifyTabShow), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	row := findRow(doc, "mute-key:agent:mac")
	if row == nil || len(row.Actions) != 1 || row.Actions[0].Action != "notify_unmute" {
		t.Fatalf("заглушённого нет в списке: %+v", row)
	}
	if _, err := s.execute(actionRequest{Action: "notify_unmute", Target: row.Actions[0].Target}); err != nil {
		t.Fatal(err)
	}
	if st.NotifyMuted("key:agent:mac") {
		t.Error("«Снова показывать» не снял тишину")
	}
}

// Точка всегда со словом (7.14): у строки с точкой есть капсула того же
// уровня, у строки без слова точки нет.
func TestNotifyDotAlwaysWithWord(t *testing.T) {
	s, st := testServer(t)
	for i, lv := range []string{"alert", "warn", "info", "ok"} {
		if _, err := st.PutNotification(&store.Notification{Key: fmt.Sprintf("night:%d", i), Level: lv, Title: "Запись " + lv}); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = st.PutNotification(&store.Notification{Key: "дело:срок", Level: "warn", Title: "Счёт", Due: time.Now().Add(-2 * time.Hour).Format(time.RFC3339)})
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, c := range doc.Components {
		for _, r := range rowsOf(c.Children) {
			if r.Style != "notify" {
				continue
			}
			seen++
			if r.Level == "" {
				continue
			}
			if len(r.Badges) == 0 || r.Badges[0].Level != r.Level || r.Badges[0].Text == "" {
				t.Errorf("%q: точка %s без слова: %+v", r.Subtitle, r.Level, r.Badges)
			}
		}
	}
	if seen < 3 {
		t.Fatalf("строк %d", seen)
	}
}
