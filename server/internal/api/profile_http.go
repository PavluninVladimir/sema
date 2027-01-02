package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const (
	profilePeerHeader    = "X-Sema-Profile-Peer"
	profileResetHeader   = "X-Sema-Profile-Reset"
	profileMetadataLimit = 32 << 10
)

type profileHTTPRequest struct {
	Method  string
	URI     string
	Headers http.Header
}

type profileHTTPResponse struct {
	Status  int
	Headers http.Header
}

func profileHeaders(h http.Header, names []string) http.Header {
	result := make(http.Header)
	for _, name := range names {
		for _, value := range h.Values(name) {
			if !strings.ContainsAny(value, "\x00\r\n") {
				result.Add(name, value)
			}
		}
	}
	return result
}

// Credentials, forwarding information, cookies and redirects never enter
// the profile envelope. Attachments keep their existing sandbox policy.
var profileRequestHeaders = []string{
	"Content-Type", "If-None-Match", uiDictHeader, "X-Sema-TZ",
}

var profileResponseHeaders = []string{
	"Content-Type", "Content-Disposition", "Content-Security-Policy",
	"ETag", "Cache-Control", "X-Content-Type-Options", "X-Frame-Options", uiDictHeader,
}

func packProfileHTTP(metadata any, body []byte) ([]byte, error) {
	header, err := json.Marshal(metadata)
	if err != nil || len(header) > profileMetadataLimit || len(body) > engine.ProfileMaxBody {
		return nil, store.ErrFederation
	}
	raw := make([]byte, 0, len(header)+1+len(body))
	raw = append(raw, header...)
	raw = append(raw, '\n')
	return append(raw, body...), nil
}

func unpackProfileHTTP(raw []byte, metadata any) ([]byte, error) {
	head, body, ok := bytes.Cut(raw, []byte{'\n'})
	if !ok || len(head) > profileMetadataLimit || len(body) > engine.ProfileMaxBody || store.Strict(head, metadata, 6) != nil {
		return nil, store.ErrFederation
	}
	return body, nil
}

func profilePeerName(peer string) string {
	if peer == "" {
		return "local"
	}
	return peer
}

func (s *Server) profileReset(w http.ResponseWriter) {
	w.Header().Set(profilePeerHeader, profilePeerName(s.eng.RemoteProfilePeer()))
	w.Header().Set(profileResetHeader, "1")
	http.Error(w, "Рабочий профиль изменился. Откройте экран снова.", http.StatusServiceUnavailable)
}

func profileReadBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Method == http.MethodGet {
		return nil, true
	}
	if r.ContentLength > engine.ProfileMaxBody {
		http.Error(w, "Запрос превышает лимит удалённого профиля.", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, engine.ProfileMaxBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "Запрос превышает лимит удалённого профиля.", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Не удалось прочитать запрос профиля.", http.StatusBadRequest)
		}
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, true
}

func (s *Server) routeProfileHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values(localSecretsHeader)) != 0 {
			s.routeLocalSecrets(w, r, next)
			return
		}
		if s.auth.Identify(r).Kind != "desk" || auth.ProfilePeer(r) != "" {
			next.ServeHTTP(w, r)
			return
		}
		peer := s.eng.RemoteProfilePeer()
		if peer != "" {
			r = r.WithContext(context.WithValue(r.Context(), profileMenuContext{}, true))
		}
		w.Header().Set(profilePeerHeader, profilePeerName(peer))
		claimed := r.Header.Get(profilePeerHeader)
		if r.Method == http.MethodPost && r.URL.Path == fullProfileCodePath {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && s.eng.FullProfileReturnPending() {
			if r.Method == http.MethodPost && r.URL.Path == "/api/action" {
				body, ok := profileReadBody(w, r)
				if !ok {
					return
				}
				action, ok := profileAction(body)
				if ok && ((action.Action == "space_profile_select" && action.Target == "") || action.Action == "space_reset_permissions") {
					next.ServeHTTP(&profileLocalWriter{ResponseWriter: w, peer: s.eng.RemoteProfilePeer}, r)
					return
				}
			}
			http.Error(w, "Завершите подтверждение возврата профиля перед изменением данных.", http.StatusConflict)
			return
		}
		if peer == "" && (claimed == "local" ||
			claimed == "" && (r.Method == http.MethodGet || !profileRoute(r.Method, r.URL.Path) || s.eng.SelectedProfilePeer() == "")) {
			if r.Method == http.MethodPost && r.URL.Path == "/api/action" {
				w = &profileLocalWriter{ResponseWriter: w, peer: s.eng.RemoteProfilePeer}
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/ui" &&
			profileLocalUI(r.URL.Query().Get("screen")) {
			next.ServeHTTP(w, r)
			return
		}
		if (r.URL.Path == "/api/action" && r.Method == http.MethodPost) || profileRoute(r.Method, r.URL.Path) {
			body, ok := profileReadBody(w, r)
			if !ok {
				return
			}
			if r.URL.Path == "/api/action" && profileLocalAction(body) {
				next.ServeHTTP(&profileLocalWriter{ResponseWriter: w, peer: s.eng.RemoteProfilePeer}, r)
				return
			}
			if (claimed != "" || r.Method != http.MethodGet) && claimed != profilePeerName(peer) {
				s.profileReset(w)
				return
			}
			if peer != "" {
				s.forwardProfileHTTP(w, r, peer, body)
				return
			}
		}
		http.Error(w, "Этот маршрут недоступен в удалённом профиле.", http.StatusForbidden)
	})
}

func (s *Server) forwardProfileHTTP(w http.ResponseWriter, r *http.Request, peer string, body []byte) {
	if !profileAllowed(r.Method, r.URL, body) {
		http.Error(w, "Операция недоступна в удалённом профиле.", http.StatusForbidden)
		return
	}
	raw, err := packProfileHTTP(profileHTTPRequest{
		Method: r.Method, URI: r.URL.RequestURI(), Headers: profileHeaders(r.Header, profileRequestHeaders),
	}, body)
	if err != nil {
		http.Error(w, "Запрос превышает лимит удалённого профиля.", http.StatusRequestEntityTooLarge)
		return
	}
	raw, err = s.eng.RequestProfileHTTP(r.Context(), peer, raw)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		denied := errors.Is(err, engine.ErrProfileDenied)
		if r.Method == http.MethodGet && r.URL.Path == "/api/ui" && r.URL.Query().Get("screen") == "memory" &&
			(denied || errors.Is(err, engine.ErrProfileTransport) && s.eng.ProfileAccessDenied(r.Context(), peer)) {
			s.handleProfileUI(w, r, true)
		} else if errors.Is(err, engine.ErrProfileTransport) || errors.Is(err, engine.ErrProfileDenied) {
			s.eng.ProfileConnectionFailed(peer)
			s.profileReset(w)
		} else {
			http.Error(w, "Сервер профиля занят. Повторите попытку.", http.StatusTooManyRequests)
		}
		return
	}
	var reply profileHTTPResponse
	body, err = unpackProfileHTTP(raw, &reply)
	if err != nil || !profileResponseStatus(reply.Status) {
		http.Error(w, "Недопустимый ответ сервера профиля.", http.StatusBadGateway)
		return
	}
	if s.eng.RemoteProfilePeer() != peer {
		s.profileReset(w)
		return
	}
	for name, values := range profileHeaders(reply.Headers, profileResponseHeaders) {
		w.Header()[name] = values
	}
	w.WriteHeader(reply.Status)
	_, _ = w.Write(body)
}

func profileResponseStatus(status int) bool {
	return status >= 200 && status < 300 || status == http.StatusNotModified || status >= 400 && status < 600
}

func (s *Server) serveProfileHTTP(ctx context.Context, peer string, raw []byte, next http.Handler) ([]byte, error) {
	if !s.eng.ProfileAccessAllowed(peer) {
		return nil, store.ErrFederation
	}
	var req profileHTTPRequest
	body, err := unpackProfileHTTP(raw, &req)
	if err != nil {
		return nil, err
	}
	if req.Method == http.MethodGet && req.URI == profileOriginPath && len(body) == 0 {
		return packProfileHTTP(profileHTTPResponse{Status: http.StatusOK}, []byte(s.auth.Origin()))
	}
	u, err := url.ParseRequestURI(req.URI)
	w := &profileResponseWriter{headers: make(http.Header)}
	if err != nil || !profileAllowed(req.Method, u, body) {
		http.Error(w, "Операция недоступна в удалённом профиле.", http.StatusForbidden)
	} else {
		r, err := http.NewRequestWithContext(auth.WithProfilePeer(ctx, peer), req.Method, req.URI, bytes.NewReader(body))
		if err != nil {
			return nil, store.ErrFederation
		}
		r.Header = profileHeaders(req.Headers, profileRequestHeaders)
		r.Header.Set("X-Sema-Layout", "desk")
		next.ServeHTTP(w, r)
	}
	if w.overflow || !profileResponseStatus(w.status) {
		return packProfileHTTP(profileHTTPResponse{Status: http.StatusBadGateway},
			[]byte("Ответ сервера профиля недоступен."))
	}
	return packProfileHTTP(profileHTTPResponse{Status: w.status, Headers: profileHeaders(w.headers, profileResponseHeaders)}, w.body.Bytes())
}

type profileResponseWriter struct {
	headers  http.Header
	status   int
	body     bytes.Buffer
	overflow bool
}

func (w *profileResponseWriter) Header() http.Header { return w.headers }

func (w *profileResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *profileResponseWriter) Write(body []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.overflow || len(body) > engine.ProfileMaxBody-w.body.Len() {
		w.overflow = true
		w.body = bytes.Buffer{}
		return 0, errors.New("ответ превышает лимит профиля")
	}
	return w.body.Write(body)
}

type profileLocalWriter struct {
	http.ResponseWriter
	peer func() string
}

func (w *profileLocalWriter) WriteHeader(status int) {
	w.Header().Set(profilePeerHeader, profilePeerName(w.peer()))
	w.ResponseWriter.WriteHeader(status)
}

func (w *profileLocalWriter) Write(p []byte) (int, error) {
	w.Header().Set(profilePeerHeader, profilePeerName(w.peer()))
	return w.ResponseWriter.Write(p)
}
