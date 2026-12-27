package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/llm"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Единственное, что получает расчёт T01 от каждого календаря, — границы
// интервалов. Объекты событий и учётные записи в него не передаются.
type sdInterval struct{ start, end time.Time }

func sdFree(window sdInterval, length time.Duration, busy []sdInterval) [][2]string {
	var out [][2]string
	if length <= 0 || !window.start.Before(window.end) {
		return out
	}
	busy = slices.Clone(busy)
	slices.SortFunc(busy, func(a, b sdInterval) int { return a.start.Compare(b.start) })
	cursor := window.start
	add := func(until time.Time) {
		if until.Sub(cursor) >= length {
			out = append(out, [2]string{cursor.Format("15:04"), until.Format("15:04")})
		}
	}
	for _, b := range busy {
		if !b.start.Before(b.end) {
			return nil
		}
		if !b.start.Before(window.end) {
			break
		}
		if !b.end.After(cursor) {
			continue
		}
		add(b.start)
		cursor = b.end
	}
	add(window.end)
	return out
}

func sdWindow(t *testing.T, p [2]string) sdInterval {
	t.Helper()
	at := func(clock string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", "2026-12-21 "+clock)
		sdCheck(t, err)
		return v
	}
	return sdInterval{at(p[0]), at(p[1])}
}

func TestSD01T01Fixture(t *testing.T) {
	c := sdRead(t)
	win := sdWindow(t, c.T01.Window)
	duration := time.Duration(c.T01.Minutes) * time.Minute
	var busy []sdInterval
	for _, s := range c.Spaces {
		busy = append(busy, sdWindow(t, s.Busy))
	}
	if duration != 30*time.Minute || !slices.Equal(c.T01.Expected, [][2]string{{"10:00", "10:30"}}) {
		t.Fatal("изменено условие T01")
	}
	slices.Reverse(busy)
	if got := sdFree(win, duration, busy); !slices.Equal(got, c.T01.Expected) {
		t.Fatalf("T01: %v", got)
	}
	if len(sdFree(win, duration, append(busy, win))) != 0 {
		t.Fatal("добавление занятости на всё окно должно закрыть интервал")
	}
	if got := sdFree(win, duration, append(busy, busy[0])); !slices.Equal(got, c.T01.Expected) {
		t.Fatal("повтор занятого интервала изменил ответ")
	}
}

func TestSD01T01StoredIntervals(t *testing.T) {
	c := sdRead(t)
	nodes := sdStart(t, c)
	win := sdWindow(t, c.T01.Window)
	var busy []sdInterval
	for _, n := range nodes {
		busy = append(busy, sdInterval{n.Start, n.End})
	}
	got := sdFree(win, time.Duration(c.T01.Minutes)*time.Minute, busy)
	if !slices.Equal(got, c.T01.Expected) {
		t.Fatalf("T01 из календарей: %v", got)
	}
	t.Log("T01, UTC", got, "обращений к модели и MCP нет")
}

// У модели выдачи прав SD-17 пока нет HTTP-контракта. Здесь вместо неё
// два независимых локальных токена чтения. Чужой токен проверяет сам сервер.
func TestSD01T06ReadBoundaries(t *testing.T) {
	c := sdRead(t)
	nodes := sdStart(t, c)
	if !slices.Equal(c.T06.Grants, [][2]string{{"A", "L"}, {"L", "B"}}) || c.T06.Denied != [2]string{"A", "B"} || !slices.Equal(c.T06.Views, []string{"link", "summary", "search"}) {
		t.Fatal("ожидалась схема А → Л → Б")
	}
	grants := map[string]string{}
	// В строке поиска и в ответе может повторяться запрос. Ищем по основе,
	// а в результатах проверяем целую метку с числовым суффиксом.
	views := func(n *sdRemote, marker string) map[string]string {
		return map[string]string{
			"link":    fmt.Sprintf("/api/files/%d", n.FileID),
			"summary": "/api/ui?screen=files",
			"search":  "/api/ui?screen=files&search=" + url.QueryEscape(strings.TrimRight(marker, "0123456789")),
		}
	}
	for _, pair := range c.T06.Grants {
		src, recipient := nodes[pair[0]], nodes[pair[1]]
		key := src.Reader
		grants[recipient.ID] = key
		for view, path := range views(src, src.Marker) {
			data := src.request(t, key, path, false, nil, 200)
			if !strings.Contains(data, src.Marker) {
				t.Fatalf("положительный контроль %s → %s: %s не содержит собственную метку", src.ID, recipient.ID, view)
			}
		}
	}
	a, l := nodes[c.T06.Denied[0]], nodes["L"]
	token := grants[c.T06.Denied[1]]
	for view, path := range views(a, a.Marker) {
		body := a.request(t, token, path, false, nil, 401)
		if strings.Contains(body, a.Marker) || strings.Contains(body, c.File) {
			t.Fatalf("T06: данные попали в отказ %s", view)
		}
	}
	// Токен Б открывает локальное содержимое Л с тем же ID, но без метки А.
	for view, path := range views(l, a.Marker) {
		body := l.request(t, token, path, false, nil, 200)
		if strings.Contains(body, a.Marker) || (view == "search" && strings.Contains(body, c.File)) {
			t.Fatalf("T06: выдача Л содержит чужой результат %s", view)
		}
	}
	a.Denied = len(c.T06.Views)
	t.Log("T06: разрешены А → Л и Л → Б, прямые запросы Б к А отклонены по всем трём путям")
}

func TestSD01T33CatalogViews(t *testing.T) {
	c := sdRead(t)
	nodes := sdStart(t, c)
	a := nodes[c.T33.Space]
	if a != nodes["A"] || !slices.Equal(c.T33.Clients, []string{"desktop", "web", "phone"}) || c.T33.ExpectedRevision != 2 {
		t.Fatal("неполный пример T33")
	}
	// Сверяем только проекции имеющегося API. Общей ревизии в нём пока нет.
	check := func(changed bool) {
		t.Helper()
		for _, n := range nodes {
			for _, client := range c.T33.Clients {
				path := "/ui?screen=settings:models~list"
				if client == "desktop" {
					path = "/api/ui?screen=settings:models~list"
				}
				data := n.request(t, n.Token, path, client == "phone", nil, 200)
				if !strings.Contains(data, c.Model) || strings.Contains(data, c.T33.Remove) != (n != a || !changed) {
					t.Fatalf("T33: %s/%s, неверный каталог после изменения=%t", n.ID, client, changed)
				}
			}
		}
	}
	check(false)
	form := url.Values{"action": {"remove_model"}, "target": {c.T33.Remove}, "screen": {"settings:models~list"}}
	a.request(t, a.Reader, "/do", false, form, 403)
	// У токена есть actions. Отказ должен прийти из allowAction.
	reason := a.request(t, a.Operator, "/api/action", false, form, 403)
	if !strings.Contains(reason, "хозяину") {
		t.Fatal("запрос отклонён до проверки действия")
	}
	check(false)
	a.request(t, a.Token, "/do", false, url.Values{"action": {"check_model"}, "target": {c.Model}, "screen": {"settings:models~list"}}, 200)
	a.Calls = 1
	a.request(t, a.Token, "/do", false, form, 200)
	check(true)
	t.Log("T33: отказ записи без полномочий, каталог изменился только в А, проверены три представления")
}

func TestSD01T34T35Boundaries(t *testing.T) {
	c := sdRead(t)
	var a *sdNode
	for _, space := range c.Spaces {
		if space.ID == "A" {
			a = sdLocal(t, c, space)
		}
	}
	if a == nil {
		t.Fatal("нет источника А")
	}
	if c.T34.Space != a.ID || !c.T34.Manual || !c.T34.Obfuscate || c.T34.Expected != "waiting_approval" || c.T34.ExternalCalls != 0 ||
		c.T35.Space != a.ID || c.T35.Actor != "member" || c.T34.Operation != "review" || c.T35.Purpose != c.T34.Operation || c.T35.Classification != store.ClassSecret ||
		c.T35.Expected != "deny" || c.T35.ExternalCalls != 0 || !slices.Equal(c.T35.Routes, []string{"desktop", "web", "api", "mcp", "background"}) {
		t.Fatal("неполный контракт T34–T35")
	}
	// Контроль измерителя. Обращаемся к настоящему клиенту модели и к MCP,
	// у которых адреса ведут только на временные локальные обработчики.
	_, err := a.eng.CheckModel(t.Context(), c.Model)
	sdCheck(t, err)
	if a.calls.Load() != 1 {
		t.Fatalf("контрольный запрос модели: %d", a.calls.Load())
	}
	ok := a.eng.RequestMCP(t.Context(), "sd01", "fixture", "task_list", map[string]any{})
	if ok.Err != "" || len(a.mock.Calls()) != 1 {
		t.Fatalf("контроль инструмента: %s, вызовов %d", ok.Err, len(a.mock.Calls()))
	}
	// Тот же сервер без клиента сохраняет запрос на подтверждение.
	// Это проверка очереди MCP, а не ещё не реализованной обфускации T34.
	wait := a.eng.RequestMCP(t.Context(), "sd01", "fixture", "task_create", map[string]any{"title": "SD01"})
	pending, err := a.st.MCPPendingList()
	sdCheck(t, err)
	if wait.Policy != engine.PolicyAsk || wait.Err != "" || wait.PendingID == 0 || len(pending) != 1 || pending[0].ID != wait.PendingID || pending[0].Tool != "task_create" || len(a.mock.Calls()) != 1 || a.calls.Load() != 1 {
		t.Fatalf("не получено ожидание подтверждения: %s, записей %d", wait.Err, len(pending))
	}
	// Реальная дверь модели с пометкой человека на файле. Клиентские
	// маршруты из T35 и полное поручение T34 этим вызовом не проверяются.
	sdCheck(t, a.st.SetContentClass("file", a.FileID, store.ClassSecret, "owner", "SD01"))
	ctx := llm.WithSubject(t.Context(), "file", a.FileID)
	d := a.eng.BeforeModel(ctx, c.Model, "проверка")
	if d.Allow || d.Class != store.ClassSecret {
		t.Fatal("ядро не запретило передачу")
	}
	before := a.calls.Load()
	if _, err := a.eng.CheckModel(ctx, c.Model); err == nil || a.calls.Load() != before {
		t.Fatal("секретный материал дошёл до модели")
	}
	blocked := a.eng.RequestMCP(t.Context(), "sd01", "fixture", "unknown", nil)
	if blocked.Policy != engine.PolicyDeny || len(a.mock.Calls()) != 1 {
		t.Fatal("неизвестный инструмент вызван")
	}
	// Шлюз регистрирует отклонённую попытку в usage с ошибкой.
	// Единственный сетевой вызов выше — разрешённый контрольный.
	calls, retries, fails := a.st.ModelCallStat(time.Unix(0, 0))
	if calls != 2 || retries != 0 || fails != 1 || a.calls.Load() != 1 {
		t.Fatalf("журнал: всего %d, повторов %d, отказов %d, отправлено %d", calls, retries, fails, a.calls.Load())
	}
	t.Log("T34–T35: инструмент ожидает подтверждения, после запрета шлюза новых отправок нет")
}
