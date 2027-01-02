package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type quickTaskRequest struct {
	Screen string `json:"screen"`
	Text   string `json:"text"`
	Token  string `json:"token"`
}

// В памяти нет исходного текста. Один пропуск означает одну попытку создания
// с одним ID, включая повторы при потере HTTP-ответа.
type quickTaskTicket struct {
	digest [32]byte
	id     string
	issued time.Time
	saved  bool
}
type quickTaskCache struct {
	mu      sync.Mutex
	tickets map[string]quickTaskTicket
}

var errQuickStale = errors.New("Условия изменились. Проверьте свойства задачи ещё раз.")

// Подтверждение сверяет исходную строку, контекст, распознанные значения,
// часовой пояс и срок. Смена даты или проекта не должна менять задачу молча.
func (s *Server) quickSubmit(req quickTaskRequest, q *quickTask, now time.Time) error {
	raw, _ := json.Marshal([]any{req.Text, q})
	fingerprint := sha256.Sum256(raw)
	cache := &s.quickTasks
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.tickets == nil {
		cache.tickets = make(map[string]quickTaskTicket)
	}
	var oldest string
	for token, ticket := range cache.tickets {
		if time.Since(ticket.issued) > 30*time.Minute {
			delete(cache.tickets, token)
			continue
		}
		if oldest == "" || ticket.issued.Before(cache.tickets[oldest].issued) {
			oldest = token
		}
	}
	if req.Token == "" {
		if len(cache.tickets) >= 512 {
			delete(cache.tickets, oldest)
		}
		q.Token = rand.Text()
		q.ID = rand.Text()
		cache.tickets[q.Token] = quickTaskTicket{digest: fingerprint, id: q.ID, issued: time.Now()}
		return nil
	}
	ticket, ok := cache.tickets[req.Token]
	if !ok || ticket.digest != fingerprint {
		return errQuickStale
	}
	q.Token, q.ID = req.Token, ticket.id
	if !ticket.saved {
		signal, err := q.signal(now)
		if err != nil {
			return err
		}
		task := store.PersonalTask{ID: q.ID, Title: q.Title, Priority: q.Priority, Due: q.Due, Project: q.Project, NewSignal: signal}
		task.Started = strings.SplitN(q.Screen, "@", 2)[0] == personalScreen+"~working"
		// Теги остаются видимыми в описании и доступны полнотекстовому фильтру.
		if len(q.Tags) > 0 {
			task.Details = "#" + strings.Join(q.Tags, " #")
		}
		if err := s.eng.Store().SavePersonalTask(task); err != nil {
			return err
		}
		ticket.saved = true
		cache.tickets[q.Token] = ticket
	}
	q.Saved = true
	return nil
}

func (s *Server) handleQuickTask(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, message string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
	}
	if crossSite(r) {
		fail(403, "Откройте Сёму в этом окне.")
		return
	}
	identity := s.auth.Identify(r).Kind
	desktop := r.Header.Get("X-Sema-Layout") == "desk" && (identity == "desk" || identity == "local" || identity == "session")
	web := r.Header.Get("HX-Request") == "true" && (identity == "session" || identity == "local")
	if !desktop && !web {
		fail(403, "Быстрый ввод доступен владельцу в приложении на Mac и веб-версии.")
		return
	}
	if desktop && outdatedClient(r) != nil {
		fail(409, "Обновите приложение Сёмы.")
		return
	}
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" {
		fail(415, "Ожидался JSON.")
		return
	}
	var req quickTaskRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(400, "Проверьте строку задачи.")
		return
	}
	st := s.eng.Store()
	projects, err := st.PersonalProjects()
	if err != nil {
		fail(500, "Не удалось получить проекты.")
		return
	}
	// Предпросмотр не меняет настройки профиля.
	zoneName := st.Setting("app.timezone", "")
	if zoneName == "" {
		zoneName = strings.TrimSpace(r.Header.Get("X-Sema-TZ"))
	}
	if zoneName == "" {
		zoneName = time.Local.String()
	}
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		fail(400, "Проверьте часовой пояс.")
		return
	}
	now := s.calendarTime().In(zone)
	q, err := parseQuickTask(req.Screen, req.Text, projects, now)
	if err != nil {
		fail(400, err.Error())
		return
	}
	if err = s.quickSubmit(req, &q, now); err != nil {
		if errors.Is(err, errQuickStale) || errors.Is(err, store.ErrPersonalTaskChanged) {
			fail(409, errQuickStale.Error())
			return
		}
		fail(400, "Не удалось создать задачу. Проверьте проект и время уведомления.")
		return
	}
	writeJSON(w, q)
}
