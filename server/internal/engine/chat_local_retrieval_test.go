package engine

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/embed"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestChatChecksMemoryBeforeCallingModels(t *testing.T) {
	primary := &fakeProvider{answer: "Готово"}
	spare := &fakeProvider{answer: "Готово запасной моделью"}
	e, st := newMemoryTestEngine(t, "primary", primary)
	e.setProvider("spare", spare)
	if err := e.SetRoleField(RoleChat, "model", "primary"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRoleField(RoleChat, "spare", "spare"); err != nil {
		t.Fatal(err)
	}
	chatID, err := st.CreateChat("Проверка памяти")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddChatMsg(chatID, "user", "Где находится справочник?"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err != nil {
		t.Fatalf("пустая память доступна: %v", err)
	}
	if primary.calls != 1 || spare.calls != 0 {
		t.Fatalf("вызовы моделей при пустой памяти: основная %d, запасная %d", primary.calls, spare.calls)
	}

	db, err := sql.Open("sqlite", filepath.Join(e.conf.Data, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE memories_fts"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err == nil || !strings.Contains(err.Error(), "не удалось прочитать память") {
		t.Fatalf("сбой поиска в памяти пропущен: %v", err)
	}
	if primary.calls != 1 || spare.calls != 0 {
		t.Fatalf("вызовы моделей после сбоя памяти: основная %d, запасная %d", primary.calls, spare.calls)
	}
}

func TestChatRetrievalUsesOnlyLocalEmbeddingsAndPermittedMemory(t *testing.T) {
	p := &fakeProvider{answer: "Готово"}
	e, st := newMemoryTestEngine(t, "external", p)
	if err := e.SetRoleField(RoleChat, "model", "external"); err != nil {
		t.Fatal(err)
	}
	if !e.chatCloud("external") {
		t.Fatal("тестовая модель должна считаться внешней")
	}
	if err := e.CreateArea("справочник", "Справочник"); err != nil {
		t.Fatal(err)
	}
	for _, area := range []store.MemoryArea{
		{Name: "код", Title: "Код", Outbound: false},
		{Name: "справочник", Title: "Справочник", Outbound: true},
		{Name: "без-доступа", Title: "Без доступа", Outbound: true},
	} {
		if err := st.SaveMemoryArea(&area); err != nil {
			t.Fatal(err)
		}
	}
	for _, memory := range []store.Memory{
		{Area: "код", Kind: store.MemFact, Text: "Справочник недоступен-наружу", Confirmed: true},
		{Area: "справочник", Kind: store.MemFact, Text: "Справочник общедоступный-адрес", Confirmed: true},
		{Area: "без-доступа", Kind: store.MemFact, Text: "Справочник невыданные-данные", Confirmed: true},
	} {
		if _, err := st.SaveMemory(&memory); err != nil {
			t.Fatal(err)
		}
	}
	e.embedder = embed.New("https://embeddings.invalid/v1", "test", "")
	chatID, err := st.CreateChat("Справочник")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddChatMsg(chatID, "user", "Справочник"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 || !strings.Contains(p.last, "общедоступный-адрес") ||
		strings.Contains(p.last, "недоступен-наружу") || strings.Contains(p.last, "невыданные-данные") {
		t.Fatalf("вызовы модели: %d; проверка выдачи памяти не прошла", p.calls)
	}
	if n, err := e.VectorsNotBuilt(); n != 0 || err != "" {
		t.Fatalf("обращение к внешнему эмбеддеру: %d, %s", n, err)
	}
}

func TestChatMemoryRequiredForUserRequests(t *testing.T) {
	external := &fakeProvider{answer: "Готово"}
	e, st := newTestEngine(t, "external", external)
	if err := e.SetRoleField(RoleChat, "model", "external"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(chatMemoryRequired.Key, "1"); err != nil {
		t.Fatal(err)
	}
	chatID, err := st.CreateChat("Проверка памяти")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddChatMsg(chatID, "user", "Где находится справочник?"); err != nil {
		t.Fatal(err)
	}
	ctx := e.requireChatMemory(t.Context())
	if _, err := e.chatAnswerStream(ctx, chatID, ""); err == nil || !strings.Contains(err.Error(), "память чата не подключена") {
		t.Fatalf("ожидался явный отказ без доступной области: %v", err)
	}
	if external.calls != 0 {
		t.Fatal("внешняя модель получила запрос без разрешённой области")
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err != nil {
		t.Fatalf("системный запрос можно обработать: %v", err)
	}
	if external.calls != 1 {
		t.Fatal("системный запрос не дошёл до модели")
	}
	if err := e.CreateArea("локальная", "Локальная"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(ctx, chatID, ""); err != nil {
		t.Fatalf("локальная память доступна, пустая выдача допустима: %v", err)
	}
	if external.calls != 2 {
		t.Fatal("успешная пустая выдача не дошла до модели")
	}
}

func TestChatRAGFailureStopsModelBeforeCalling(t *testing.T) {
	external := &fakeProvider{answer: "Готово"}
	e, st := newMemoryTestEngine(t, "external", external)
	if err := e.SetRoleField(RoleChat, "model", "external"); err != nil {
		t.Fatal(err)
	}
	chatID, err := st.CreateChat("Проверка поиска файлов")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddChatMsg(chatID, "user", "Покажи файл смета.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err != nil {
		t.Fatalf("доступный поиск без совпадений: %v", err)
	}

	db, err := sql.Open("sqlite", filepath.Join(e.conf.Data, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE attachments"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chatAnswerStream(t.Context(), chatID, ""); err == nil || !strings.Contains(err.Error(), "не удалось найти внутренние данные") {
		t.Fatalf("сбой поиска файла пропущен: %v", err)
	}
	if external.calls != 1 {
		t.Fatalf("внешняя модель получила запрос после сбоя поиска: %d вызовов", external.calls)
	}
}
