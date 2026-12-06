package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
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

func (s *Server) slowRequestsFragment(_, _ string, _ int) ([]Component, error) {
	components := []Component{{Type: "text", Style: "secondary",
		Text: fmt.Sprintf("%d–%d мс · предупреждение. Дольше %d мс · критическая задержка. До 30 последних замеров за 7 дней.",
			slowRequestWarnMS, slowRequestCritMS, slowRequestCritMS)}}
	rows, err := s.eng.Store().RecentSlowRequests(30)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		components = append(components, Component{Type: "text", Text: "Долгие запросы пока не зарегистрированы"})
	}
	for _, r := range rows {
		source := "Сервер"
		detail := fmt.Sprintf("Сборка %d мс · разметка %d мс · меню %d мс · SQLite %d мс (самый долгий %d мс)",
			r.BuildMS, r.RenderMS, r.MenuMS, r.SQLMS, r.SQLMaxMS)
		if r.Method == http.MethodPost {
			detail = fmt.Sprintf("Действие %d мс · %s", r.ActionMS, detail)
		}
		if r.Source == "browser" {
			source = "Браузер"
			detail = fmt.Sprintf("Сервер %d мс · передача и ожидание %d мс", r.ServerMS, r.TotalMS-r.ServerMS)
		}
		method := "Открытие"
		if r.Method == http.MethodPost {
			method = "Действие"
		}
		level, severity := "warn", "Предупреждение"
		if r.TotalMS > slowRequestCritMS {
			level, severity = "bad", "Критическая задержка"
		}
		components = append(components, Component{Type: "row", Layout: "wide",
			Subtitle: timingSections[r.Section] + " · " + method + " · " + source,
			Caption:  detail, Meta: r.At.Local().Format("02.01 15:04:05"),
			Badges: []Badge{{Text: fmt.Sprintf("%d мс · %s", r.TotalMS, severity), Color: levelColor(level)}}})
	}
	return components, nil
}
