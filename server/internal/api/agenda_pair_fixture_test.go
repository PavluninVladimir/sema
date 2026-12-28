package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const agendaPairLifetime = 15 * time.Minute

// TestPWAAgendaPairFixture запускает два экземпляра на временных базах.
// Файл SEMA_PAIR_URLS получает ссылки на вход в порядке HOST_A, HOST_B.
func TestPWAAgendaPairFixture(t *testing.T) {
	certFile, keyFile := os.Getenv("SEMA_PAIR_CERT"), os.Getenv("SEMA_PAIR_KEY")
	urlsFile := os.Getenv("SEMA_PAIR_URLS")
	hostA, hostB := os.Getenv("SEMA_PAIR_HOST_A"), os.Getenv("SEMA_PAIR_HOST_B")
	if certFile == "" || keyFile == "" || urlsFile == "" || hostA == "" || hostB == "" {
		t.Skip("для стенда нужны SEMA_PAIR_CERT, SEMA_PAIR_KEY, SEMA_PAIR_URLS, SEMA_PAIR_HOST_A и SEMA_PAIR_HOST_B")
	}
	if !regexp.MustCompile(`^sema-a-[a-z0-9]{1,55}\.localhost$`).MatchString(hostA) ||
		!regexp.MustCompile(`^sema-b-[a-z0-9]{1,55}\.localhost$`).MatchString(hostB) {
		t.Fatal("нужны отдельные имена sema-a-<код>.localhost и sema-b-<код>.localhost")
	}
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Europe/Samara")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(zone)
	day := now.Format(time.DateOnly)
	var urls []string
	serveErr := make(chan error, 2)
	for i, host := range []string{hostA, hostB} {
		if err := certificate.Leaf.VerifyHostname(host); err != nil {
			t.Fatal(err)
		}
		s, st := testServer(t)
		seedAgendaPair(t, st, host, now, i == 1)
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := net.JoinHostPort(host, strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
		start := "/start/" + rand.Text()
		server := &http.Server{
			ReadHeaderTimeout: 5 * time.Second,
			TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}},
			Handler:           agendaPairHandler(s, address, start, day),
		}
		t.Cleanup(func() { _ = server.Close(); _ = listener.Close() })
		go func() { serveErr <- server.ServeTLS(listener, "", "") }()
		urls = append(urls, "https://"+address+start)
	}
	deadline := time.Now().Add(agendaPairLifetime)
	if testDeadline, ok := t.Deadline(); ok && testDeadline.Add(-time.Second).Before(deadline) {
		deadline = testDeadline.Add(-time.Second)
	}
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := publishAgendaPairURLs(urlsFile, strings.Join(urls, "\n")+"\n"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(urlsFile) })
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		t.Fatal(err)
	}
}

func seedAgendaPair(t *testing.T, st *store.Store, host string, now time.Time, shared bool) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.SetSetting(auth.SettingLocalOpen, "false"))
	check(st.SetSetting(auth.SettingLocalHosts, host))
	check(st.SaveAccounts([]*store.Account{{Name: "проба", Email: "demo@example.test", Host: "127.0.0.1", Port: 1}}))
	settings, rev, err := st.AgendaSettings()
	check(err)
	settings.Mode, settings.Visibility, settings.Tasks = store.ProfileNormal, "details", true
	title := "Задача первого пространства"
	if shared {
		settings.Visibility = "busy"
		title = "Задача второго пространства"
		start := time.Date(now.Year(), now.Month(), now.Day(), 11, 0, 0, 0, now.Location())
		check(st.SaveCalendarEvent(calendar.Event{
			ID: rand.Text(), Calendar: "local", Zone: now.Location().String(), Start: start, End: start.Add(time.Hour),
			Title: "Встреча только для второго пространства", Notes: "Вымышленная закрытая заметка",
		}))
	}
	check(st.SaveAgendaSettings(settings, rev))
	check(st.SavePersonalTask(store.PersonalTask{ID: rand.Text(), Title: title, Due: now.Format(time.DateOnly)}))
}

func agendaPairHandler(s *Server, address, start, day string) http.Handler {
	app := s.Handler()
	var used atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address || r.TLS == nil {
			http.Error(w, "Откройте точный HTTPS-адрес стенда", http.StatusMisdirectedRequest)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/start/") {
			app.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet || r.URL.Path != start || !used.CompareAndSwap(false, true) {
			http.NotFound(w, r)
			return
		}
		token, err := s.auth.OpenSession(1, "стенд", "127.0.0.1", "проверка общей повестки")
		if err != nil {
			http.Error(w, "Не удалось открыть сессию стенда", http.StatusInternalServerError)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "sema_session", Value: token, Path: "/", HttpOnly: true,
			Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: int(agendaPairLifetime.Seconds())})
		http.Redirect(w, r, "/#screen=agenda&date="+day, http.StatusSeeOther)
	})
}

func publishAgendaPairURLs(path, urls string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".agenda-pair-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(urls)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), path)
}
