package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

const (
	slowRequestWarnMS    = 100
	slowRequestCritMS    = 200
	slowRequestQueueSize = 32
	browserTimingPath    = "/api/browser-timing"
	timingSectionHeader  = "X-Sema-Timing-Section"
	slowRequestsPart     = "slow-requests"
)

// В журнал и заголовок попадают только эти названия групп.
var timingSections = map[string]string{
	"tasks": "Задачи", "files": "Файлы", "health": "Здоровье",
	"inbox": "Почта", "chat": "Чаты", "calendar": "Календарь",
	"settings": "Настройки", "memory": "Память", "modules": "Модули",
	"scripts": "Сценарии", "notify": "Уведомления", "other": "Другие экраны",
}

func timingSection(screen string) string {
	switch {
	case isCalendarScreen(screen):
		return "calendar"
	case strings.HasPrefix(screen, mailClientScreen), strings.HasPrefix(screen, "msg:"),
		strings.HasPrefix(screen, "account-sync:"), strings.HasPrefix(screen, "senders"),
		screen == purgedScreen, screen == "digest:groups":
		return "inbox"
	case screen == "ask", strings.HasPrefix(screen, "chat:"):
		return "chat"
	case strings.HasPrefix(screen, "module:"), strings.HasPrefix(screen, "modules@"):
		return "modules"
	case strings.HasPrefix(screen, "script:"):
		return "scripts"
	}
	base, _, _ := strings.Cut(screen, ":")
	base, _, _ = strings.Cut(base, "@")
	base, _, _ = strings.Cut(base, "~")
	if _, ok := timingSections[base]; ok {
		return base
	}
	return "other"
}

type slowRequestQueue struct {
	mu            sync.Mutex
	pending       []store.SlowRequest
	writing       bool
	browserWindow time.Time
	browserCount  int
	probe         sync.Mutex
}

func (s *Server) recordSlowRequest(r store.SlowRequest) {
	q := &s.slowRequests
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) >= slowRequestQueueSize {
		return
	}
	if r.Source == "browser" {
		if r.At.Sub(q.browserWindow) >= time.Second {
			q.browserWindow, q.browserCount = r.At, 0
		}
		if q.browserCount >= 8 {
			return
		}
		q.browserCount++
	}
	q.pending = append(q.pending, r)
	if !q.writing {
		q.writing = true
		go s.writeSlowRequests()
	}
}

func (s *Server) writeSlowRequests() {
	q := &s.slowRequests
	for {
		q.mu.Lock()
		batch := q.pending
		q.pending = nil
		if len(batch) == 0 {
			q.writing = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
		if err := s.eng.Store().AddSlowRequests(batch); err != nil {
			log.Printf("история долгих запросов: %v", err)
		}
	}
}

func (s *Server) handleBrowserTiming(w http.ResponseWriter, r *http.Request) {
	if !requireHtmx(w, r) {
		return
	}
	if !s.mayAdmin(r) {
		http.Error(w, "замеры доступны владельцу Сёмы", http.StatusForbidden)
		return
	}
	var sample struct {
		Section  string `json:"section"`
		Method   string `json:"method"`
		TotalMS  int64  `json:"total_ms"`
		ServerMS int64  `json:"server_ms"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sample); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "неверный замер", http.StatusBadRequest)
		return
	}
	_, known := timingSections[sample.Section]
	if !known || (sample.Method != http.MethodGet && sample.Method != http.MethodPost) ||
		sample.ServerMS < 0 || sample.ServerMS > sample.TotalMS || sample.TotalMS > 300_000 {
		http.Error(w, "неверный замер", http.StatusBadRequest)
		return
	}
	if sample.TotalMS >= slowRequestWarnMS &&
		(sample.ServerMS < slowRequestWarnMS || sample.TotalMS-sample.ServerMS >= slowRequestWarnMS ||
			(sample.TotalMS > slowRequestCritMS && sample.ServerMS <= slowRequestCritMS)) {
		s.recordSlowRequest(store.SlowRequest{At: time.Now(), Section: sample.Section, Method: sample.Method,
			Source: "browser", TotalMS: sample.TotalMS, ServerMS: sample.ServerMS})
	}
	w.WriteHeader(http.StatusNoContent)
}

// Повторно собираем только основной экран из списка. Адрес исходного запроса
// не хранится, а его действие и браузерную задержку воспроизвести нельзя.
var slowProbeScreens = map[string]string{
	"inbox": "inbox", "files": "files", "tasks": "tasks", "modules": "modules",
	"health": "health", "settings": settingsOverview, "scripts": "scripts",
	"memory": "memory", "notify": notifyScreen,
}

func slowProbeScreen(r store.SlowRequest) string {
	if r.Source != "server" || r.Method != http.MethodGet {
		return ""
	}
	return slowProbeScreens[r.Section]
}

func slowRequestsAddress() string {
	return withHighlight("health", hlSection(slowRequestsPart))
}

func (s *Server) slowRequestAction(req actionRequest) (string, error) {
	number, stamp, ok := strings.Cut(req.Target, "@")
	id, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil || id < 1 {
		return "", errors.New("неверный номер замера")
	}
	st := s.eng.Store()
	row, err := st.SlowRequest(id, stamp)
	if errors.Is(err, sql.ErrNoRows) {
		// В открытом браузере запись могла истечь по сроку хранения.
		return slowRequestsAddress(), nil
	}
	if err != nil {
		return "", err
	}
	if row.ClosedAt != "" {
		return slowRequestsAddress(), nil
	}
	if req.Action == "slow_request_close" {
		return slowRequestsAddress(), st.CloseSlowRequest(row)
	}

	screen := slowProbeScreen(row)
	if screen == "" {
		return "", errors.New("для этой записи контрольный замер недоступен")
	}
	if !s.slowRequests.probe.TryLock() {
		return "", errors.New("контрольный замер уже выполняется")
	}
	defer s.slowRequests.probe.Unlock()
	started := time.Now()
	doc, err := s.buildScreenForPhone(screen, "", "", defaultRows, false, false, asPrefetch())
	if err != nil {
		return "", err
	}
	if doc.partial {
		return "", errors.New("для этого экрана нужен полный запрос")
	}
	if _, err := web.Render(toScreen(doc)); err != nil {
		return "", err
	}
	return slowRequestsAddress(), st.SaveSlowRequestCheck(row, time.Since(started).Milliseconds())
}

func slowRequestBadge(ms int64) Badge {
	level, severity := "ok", "В норме"
	switch {
	case ms > slowRequestCritMS:
		level, severity = "bad", "Критическая задержка"
	case ms >= slowRequestWarnMS:
		level, severity = "warn", "Предупреждение"
	}
	return Badge{Text: fmt.Sprintf("%d мс · %s", ms, severity), Color: levelColor(level)}
}

func slowRequestRow(r store.SlowRequest) Component {
	source := "Сервер"
	detail := fmt.Sprintf("Сборка %d мс · разметка %d мс · меню %d мс · SQLite %d мс (самый долгий %d мс)",
		r.BuildMS, r.RenderMS, r.MenuMS, r.SQLMS, r.SQLMaxMS)
	method := "Открытие"
	if r.Method == http.MethodPost {
		method = "Действие"
		detail = fmt.Sprintf("Действие %d мс · %s", r.ActionMS, detail)
	}
	if r.Source == "browser" {
		source = "Браузер"
		detail = fmt.Sprintf("Сервер %d мс · передача и ожидание %d мс", r.ServerMS, r.TotalMS-r.ServerMS)
	}
	row := Component{Type: "row", Layout: "wide", ID: fmt.Sprintf("slow-request-%d", r.ID),
		Subtitle: timingSections[r.Section] + " · " + method + " · " + source,
		Caption:  detail, Meta: r.At.Local().Format("02.01 15:04:05"),
		Badges: []Badge{slowRequestBadge(r.TotalMS)}}
	if r.CheckedAt != "" {
		row.Caption += " · Контрольный замер · " + whenText(r.CheckedAt)
		check := slowRequestBadge(r.CheckMS)
		check.Text = "Повторно · " + check.Text
		row.Badges = append(row.Badges, check)
	}
	if r.ClosedAt != "" {
		row.Meta += " · закрыт " + whenText(r.ClosedAt)
		return row
	}
	target := fmt.Sprintf("%d@%s", r.ID, r.At.UTC().Format(time.RFC3339))
	if slowProbeScreen(r) != "" {
		row.Actions = append(row.Actions, Action{Action: "slow_request_recheck", Target: target, Label: "Перепроверить"})
	}
	closeRow := Action{Action: "slow_request_close", Target: target, Label: "Закрыть"}
	if r.CheckedAt != "" && r.CheckMS < slowRequestWarnMS {
		closeRow.Style = "primary"
	}
	row.Actions = append(row.Actions, closeRow)
	return row
}

func (s *Server) slowRequestsFragment(_, _ string, _ int) ([]Component, error) {
	components := []Component{
		{Type: "text", Style: "secondary", Text: fmt.Sprintf(
			"%d–%d мс · предупреждение. Дольше %d мс · критическая задержка. До 30 последних замеров за 7 дней.",
			slowRequestWarnMS, slowRequestCritMS, slowRequestCritMS)},
		{Type: "button", Actions: []Action{{Action: "$refresh_fragment", Label: "Обновить список"}}},
	}
	rows, err := s.eng.Store().RecentSlowRequests(30)
	if err != nil {
		return nil, err
	}
	var closed []Component
	canRecheck := false
	for _, r := range rows {
		row := slowRequestRow(r)
		if r.ClosedAt != "" {
			closed = append(closed, row)
			continue
		}
		canRecheck = canRecheck || slowProbeScreen(r) != ""
		components = append(components, row)
	}
	if canRecheck {
		components = append(components, Component{Type: "text", Style: "secondary",
			Text: "Перепроверка измеряет сборку основного экрана раздела без внешних вызовов."})
	}
	if len(rows) == len(closed) {
		components = append(components, Component{Type: "text", Text: "Открытых записей нет"})
	}
	if len(closed) > 0 {
		components = append(components, Component{Type: "section", ID: "slow-requests-closed",
			Title: "Закрытые", Collapsed: true, Children: closed})
	}
	return components, nil
}
