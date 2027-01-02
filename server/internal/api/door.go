package api

// Временная дверь для браузера (Сёма на Mac).
//
// Сёма на Mac говорит со своим Сёмой по пропуску — через файл-сокет или порт
// на петле. Браузер этого пропуска не знает, а некоторым ссылкам Сёмы он
// нужен: «Подключить Google» (страница согласия и возврат с неё), вложения
// черновиков, записи разговоров, возврат с входа на сервер MCP. Поэтому по
// просьбе приложения Сёма открывает на петле временный порт — дверь — и
// выдаёт ссылку с одноразовым билетом. Браузер предъявляет билет, получает
// cookie двери и дальше ходит только туда, ради чего дверь открыли, и только
// чтением (GET и HEAD): действия через дверь не выполняются.
//
// Возврат с входа на сервер MCP браузер приносит без cookie: страницу входа
// он открыл не через дверь, а прямо у чужого сервера. Его пускает сам state
// — одноразовый, живёт минуты и начат приложением (`MCPLoginWho`).
//
// Дверь закрывается сама, когда ею давно не пользовались, и вместе с Сёмой.
// Порт двери от запуска к запуску один и тот же, пока свободен: по адресу
// возврата сервер входа MCP помнит регистрацию Сёмы, и новый порт каждый
// раз значил бы новую регистрацию.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"net/url"
	urlpath "path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
)

const (
	deskDoorPath = "/api/desk/door" // POST от приложения: ссылка для браузера
	doorEnter    = "/door/"         // GET /door/<билет>
	doorCookie   = "sema_door"
)

type door struct {
	mu      sync.Mutex
	inner   http.Handler // весь Сёма за protect; nil — соберётся при открытии
	ln      net.Listener
	srv     *http.Server
	origin  string
	tickets map[string]doorPass
	keys    map[string]doorPass
	last    time.Time
	timer   *time.Timer
	idle    time.Duration // 0 — от срока входа MCP (doorIdle)
}

// doorPass — билет (path — куда вести) или cookie двери (paths — куда можно).
type doorPass struct {
	path  string
	paths []string
	until time.Time
}

// doorIdle — сколько дверь ждёт без дела. Возврат с входа MCP приходит в
// пределах срока его state, поэтому дверь живёт не меньше этого срока и ещё
// пять минут.
func (s *Server) doorIdle() time.Duration {
	if s.door.idle > 0 {
		return s.door.idle
	}
	ttl := 10 * time.Minute
	if s.eng != nil {
		if t, _, _ := s.eng.MCPLoginLimits(); t > ttl {
			ttl = t
		}
	}
	return ttl + 5*time.Minute
}

// doorPort — порт двери для этого каталога данных: один и тот же от запуска
// к запуску, из верхнего диапазона, где система раздаёт временные порты.
func doorPort(dataDir string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(dataDir))
	return 49152 + int(h.Sum32()%16000)
}

// doorOrigin открывает дверь, если она закрыта, и возвращает её адрес.
func (s *Server) doorOrigin() (string, error) {
	d := &s.door
	d.mu.Lock()
	defer d.mu.Unlock()
	return s.doorOpenLocked()
}

func (s *Server) doorOpenLocked() (string, error) {
	d := &s.door
	d.last = time.Now()
	if d.ln != nil {
		return d.origin, nil
	}
	if d.inner == nil {
		d.inner = s.Handler()
	}
	var ln net.Listener
	var err error
	if s.eng != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(doorPort(s.eng.DataDir())))
	}
	if ln == nil {
		// привычный порт занят — любой свободный: вход MCP просто
		// зарегистрирует Сёму заново
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return "", fmt.Errorf("временный порт для браузера не открылся: %w", err)
		}
	}
	d.ln = ln
	d.origin = "http://" + ln.Addr().String()
	d.srv = &http.Server{
		Handler:           s.doorHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		WriteTimeout:      5 * time.Minute,
	}
	if d.tickets == nil {
		d.tickets = map[string]doorPass{}
		d.keys = map[string]doorPass{}
	}
	go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(d.srv, ln)
	idle := s.doorIdle()
	d.timer = time.AfterFunc(idle, s.doorTick)
	return d.origin, nil
}

// doorTick — проверка простоя: давно не пользовались — закрыть.
func (s *Server) doorTick() {
	d := &s.door
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ln == nil {
		return
	}
	idle := s.doorIdle()
	if left := idle - time.Since(d.last); left > 0 {
		d.timer = time.AfterFunc(left, s.doorTick)
		return
	}
	d.closeLocked()
}

func (d *door) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeLocked()
}

func (d *door) closeLocked() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if d.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = d.srv.Shutdown(ctx)
		cancel()
	}
	d.ln, d.srv, d.origin = nil, nil, ""
	d.tickets, d.keys = nil, nil
}

// doorLink — ссылка с одноразовым билетом на путь Сёмы.
func (s *Server) doorLink(path string) (string, error) {
	u, err := url.Parse(path)
	if err != nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		strings.Contains(path, `\`) || u.Host != "" || u.Scheme != "" {
		return "", errors.New("дверь для браузера ведёт только на путь Сёмы, например /api/calendar/google/authorize")
	}
	if strings.HasPrefix(u.Path, doorEnter) || u.Path == deskDoorPath || u.Path == "/" ||
		strings.HasPrefix(urlpath.Clean(u.Path)+"/", "/api/desk/transfer/") {
		return "", errors.New("через дверь этот путь не открывается")
	}
	d := &s.door
	d.mu.Lock()
	defer d.mu.Unlock()
	origin, err := s.doorOpenLocked()
	if err != nil {
		return "", err
	}
	ticket, err := doorSecret()
	if err != nil {
		return "", err
	}
	d.tickets[ticket] = doorPass{path: u.RequestURI(), paths: doorPaths(u.Path), until: time.Now().Add(s.doorIdle())}
	return origin + doorEnter + ticket, nil
}

// doorPaths — куда браузеру можно после билета: сам путь и возврат его
// входа, если это вход (страница согласия Google возвращает браузер на
// свой путь Сёмы).
func doorPaths(p string) []string {
	out := []string{p}
	if strings.HasPrefix(p, "/api/calendar/google/") {
		out = append(out, calendarCallbackPath)
	}
	return out
}

func doorSecret() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// doorHandler — всё, что приходит в дверь.
func (s *Server) doorHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "через временную дверь Сёма только показывает: действия — в окне Сёмы", http.StatusMethodNotAllowed)
			return
		}
		if !auth.IsLoopback(r) {
			http.Error(w, "временная дверь — только для этой машины", http.StatusForbidden)
			return
		}
		d := &s.door
		p := r.URL.Path
		switch {
		case strings.HasPrefix(urlpath.Clean(p)+"/", "/api/desk/transfer/"):
			http.Error(w, "Перенос доступен только в приложении на Mac", http.StatusForbidden)
			return
		case strings.HasPrefix(p, doorEnter):
			s.doorEnter(w, r, strings.TrimPrefix(p, doorEnter))
			return
		case p == "/":
			// сюда браузер приходит после входа: вход закончен, дальше — окно
			doorDone(w)
			return
		case p == engine.MCPCallbackPath && s.eng != nil && s.eng.MCPLoginWho(r.URL.Query().Get("state")) == "desk":
			// возврат с входа MCP, начатого приложением: пускает сам state
		default:
			c, err := r.Cookie(doorCookie)
			if err != nil || !d.allows(c.Value, p) {
				http.Error(w, "временная дверь Сёмы пускает только по ссылке из окна Сёмы: нажмите кнопку там ещё раз", http.StatusForbidden)
				return
			}
		}
		d.mu.Lock()
		d.last = time.Now()
		inner := d.inner
		d.mu.Unlock()
		in := r.Clone(r.Context())
		in.Header.Del("Cookie")
		if inner == nil || !auth.AsDesk(in) {
			http.Error(w, "Сёма на Mac не запущен — временная дверь закрыта", http.StatusForbidden)
			return
		}
		inner.ServeHTTP(w, in)
	})
}

// doorEnter — билет из ссылки: одноразовый, меняется на cookie двери.
func (s *Server) doorEnter(w http.ResponseWriter, r *http.Request, ticket string) {
	d := &s.door
	d.mu.Lock()
	pass, ok := d.tickets[ticket]
	delete(d.tickets, ticket)
	if !ok || time.Now().After(pass.until) {
		d.mu.Unlock()
		http.Error(w, "ссылка уже использована или устарела: нажмите кнопку в окне Сёмы ещё раз", http.StatusForbidden)
		return
	}
	key, err := doorSecret()
	if err != nil {
		d.mu.Unlock()
		http.Error(w, "нет случайных чисел", http.StatusInternalServerError)
		return
	}
	idle := s.doorIdle()
	d.keys[key] = doorPass{paths: pass.paths, until: time.Now().Add(idle)}
	d.last = time.Now()
	d.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: doorCookie, Value: key, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(idle.Seconds())})
	http.Redirect(w, r, pass.path, http.StatusSeeOther)
}

// allows — cookie двери пускает на этот путь.
func (d *door) allows(key, path string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	pass, ok := d.keys[key]
	if !ok || time.Now().After(pass.until) {
		return false
	}
	for _, p := range pass.paths {
		if p == path {
			return true
		}
	}
	return false
}

func doorDone(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	fmt.Fprint(w, `<!doctype html><html lang="ru"><meta charset="utf-8"><title>Сёма</title>`+
		`<body style="font:16px/1.5 system-ui,sans-serif;margin:15vh auto;max-width:28em;padding:0 1em;color:#222">`+
		`<h1 style="font-size:20px">Готово</h1><p>Вернитесь в окно Сёмы — эту вкладку можно закрыть.</p></body></html>`)
}

// handleDeskDoor — `POST /api/desk/door` {path}: ссылка для браузера.
// Просит только само приложение: у браузера и токенов своя дорога.
func (s *Server) handleDeskDoor(w http.ResponseWriter, r *http.Request) {
	if s.auth.Identify(r).Kind != "desk" {
		http.Error(w, "временную дверь для браузера открывает только Сёма на Mac", http.StatusForbidden)
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "нужен JSON {\"path\": \"/…\"}", http.StatusBadRequest)
		return
	}
	link, err := s.doorLink(body.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"url": link})
}
