package api

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Проверки нового языка «Сводка» на экранах-списках: состав документа, а не
// разметка. Разметку глазами здесь не увидеть, поэтому смотрим то же, что
// увидит клиент, — компоненты.

// findIn — первый компонент такого вида на всём экране, включая вложенные.
func findIn(cs []Component, kind string) *Component {
	for i := range cs {
		if cs[i].Type == kind {
			return &cs[i]
		}
		if c := findIn(cs[i].Children, kind); c != nil {
			return c
		}
	}
	return nil
}

func rowsOf(cs []Component) []Component {
	var out []Component
	for i := range cs {
		if cs[i].Type == "row" {
			out = append(out, cs[i])
		}
		out = append(out, rowsOf(cs[i].Children)...)
	}
	return out
}

// Записи разложены по тому, что нужно от человека (ux-audit-fixes 7.1):
// «Решить», «Сделать», «Скоро», «Знать», и подпись экрана говорит, сколько
// ждёт вас — то же число, что в меню.
func TestNotificationsGroupedByKind(t *testing.T) {
	s, st := testServer(t)
	soon := time.Now().Add(72 * time.Hour).Format(time.RFC3339)
	записи := []struct {
		n     store.Notification
		group string
	}{
		{store.Notification{Key: "night:a", Level: "info", Title: "Отчёт по серверу"}, "Знать · 1"},
		{store.Notification{Key: "ssh:1", Level: "warn", Title: "Команда ждёт подтверждения",
			Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh", Label: "Выполнить"}}}, "Решить · 1"},
		{store.Notification{Key: "balance:x", Level: "warn", Title: "На счёте x не хватает денег"}, "Сделать · 1"},
		{store.Notification{Key: "дело:y", Source: "mail", Level: "warn", Title: "Счёт за свет", Due: soon}, "Скоро · 1"},
	}
	for i := range записи {
		записи[i].n.Source = map[bool]string{true: записи[i].n.Source, false: "core"}[записи[i].n.Source != ""]
		if _, err := st.PutNotification(&записи[i].n); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var порядок []string
	группа := map[string]string{}
	for _, c := range doc.Components {
		if c.Type != "section" || c.Title == "" {
			continue
		}
		порядок = append(порядок, c.Title)
		for _, r := range rowsOf(c.Children) {
			группа[r.Subtitle] = c.Title
		}
	}
	if strings.Join(порядок, " | ") != "Решить · 1 | Сделать · 1 | Скоро · 1 | Знать · 1" {
		t.Fatalf("группы: %v", порядок)
	}
	for _, з := range записи {
		if группа[з.n.Title] != з.group {
			t.Errorf("запись %q в группе %q, ждали %q", з.n.Title, группа[з.n.Title], з.group)
		}
	}
	if !strings.Contains(doc.Subheading, "1 решение и 1 дело ждут вас") {
		t.Errorf("подпись экрана: %q", doc.Subheading)
	}
	if s.eng.NotifyCounter() != 2 {
		t.Errorf("в меню %d, а на экране ждут два", s.eng.NotifyCounter())
	}
}

// Пустой экран уведомлений объясняет себя, а не молчит серой строкой.
func TestNotificationsEmptyStateExplains(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen(notifyScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	// первой стоит скрытая строка «Пуши на этом устройстве» (pushOffer): ищем
	// именно объяснение пустоты, а не первую попавшуюся строку
	var empty *Component
	for i := range doc.Components {
		if doc.Components[i].Type == "row" && doc.Components[i].Style == "empty" {
			empty = &doc.Components[i]
			break
		}
	}
	if empty == nil {
		t.Fatal("на пустом экране нет объяснения пустоты")
	}
	if len(empty.Caption) < 40 {
		t.Errorf("объяснение слишком короткое: %q", empty.Caption)
	}
}

// «Отправители»: заголовка раздела со счётчиком нет — счётчик стоит в
// фильтре; меню «…» остаётся только там, где есть второе действие.
func TestSendersWithoutExtraTitleAndMenu(t *testing.T) {
	s, st := testServer(t)
	if err := st.AddRule("sender", "спамер@пример.рф", "spam"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRule("sender", "свой@пример.рф", "ham"); err != nil {
		t.Fatal(err)
	}
	for _, отбор := range []string{"spam", "ham"} {
		doc, err := s.buildScreen("senders", отбор, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range doc.Components {
			if c.Type == "section" && strings.Contains(c.Title, "Отправител") {
				t.Errorf("%s: заголовок раздела повторяет счётчик фильтра: %q", отбор, c.Title)
			}
		}
		рядов := rowsOf(doc.Components)
		if len(рядов) != 1 {
			t.Fatalf("%s: строк %d, ждали одну", отбор, len(рядов))
		}
		r := рядов[0]
		if отбор == "ham" && len(r.Menu) != 0 {
			t.Errorf("ham: меню «…» с одним действием-двойником: %+v", r.Menu)
		}
		if отбор == "spam" && len(r.Menu) == 0 {
			t.Error("spam: «Удалить правило» должно оставаться в меню")
		}
		if len(r.Facts) == 0 {
			t.Errorf("%s: счётчики склеены в подпись, а не разложены фактами", отбор)
		}
		if r.Badge != "" {
			t.Errorf("%s: капсула %q повторяет вкладку — норма молчит", отбор, r.Badge)
		}
	}
}

// «Файлы» и «Модули»: счётчики из подписи уехали в строку чисел.
func TestCountersInNumbersRow(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen("modules", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	числа := findIn(doc.Components, "figs")
	if числа == nil || len(числа.Children) == 0 {
		t.Fatal("на «Модулях» нет строки чисел")
	}
	for _, д := range числа.Children {
		if д.Text == "" || д.Title == "" {
			t.Errorf("число без значения или подписи: %+v", д)
		}
	}
	if strings.Contains(doc.Subheading, " · ") {
		t.Errorf("подпись «Модулей» всё ещё склеена через «·»: %q", doc.Subheading)
	}
	// на пустой базе файлов нет: экран должен объяснять пустоту
	files, err := s.buildScreen("files", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(files.Subheading, " · ") {
		t.Errorf("подпись «Файлов» всё ещё склеена через «·»: %q", files.Subheading)
	}
	empty := findIn(files.Components, "row")
	if empty == nil || empty.Style != "empty" {
		t.Fatal("на пустом экране файлов нет объяснения пустоты")
	}
}

// «Скрипты» на пустой базе объясняют, что такое скрипт и как завести первый.
func TestScriptsEmptyStateExplains(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen("scripts", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	empty := findIn(doc.Components, "row")
	if empty == nil || empty.Style != "empty" {
		t.Fatal("на пустом экране скриптов нет объяснения пустоты")
	}
	if !strings.Contains(empty.Caption, "чате") {
		t.Errorf("не сказано, что скрипт проще попросить в чате: %q", empty.Caption)
	}
}
