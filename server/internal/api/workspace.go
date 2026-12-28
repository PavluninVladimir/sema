package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/PavluninVladimir/sema/server/internal/embed"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func (s *Server) registerWorkspace(mux *http.ServeMux) {
	const base = "/api/workspaces/v1/"
	mux.HandleFunc("GET "+base+"{space}/models", s.workspaceModels)
	mux.HandleFunc("PUT "+base+"{space}/models", s.workspacePublishModels)
	mux.HandleFunc("GET "+base+"{space}/settings", s.workspaceSettings)
	mux.HandleFunc("GET "+base+"{space}/settings/history", s.workspaceSettingsHistory)
	mux.HandleFunc("POST "+base+"{space}/settings/check", s.workspaceSettingsChange)
	mux.HandleFunc("PUT "+base+"{space}/settings", s.workspaceSettingsChange)
	mux.HandleFunc("GET "+base+"self", s.workspaceSelf)
	mux.HandleFunc("GET "+base+"{space}/work", s.workspaceReadWork)
	mux.HandleFunc("POST "+base+"{space}/members", s.workspaceGrant)
	mux.HandleFunc("POST "+base+"{space}/revoke", s.workspaceRevoke)
	mux.HandleFunc("PUT "+base+"{space}/blocks", s.workspaceBlocks)
	mux.HandleFunc("POST "+base+"{space}/decision", s.workspaceCheck)
	mux.HandleFunc("GET "+base+"{space}/files/{id}", s.workspaceFile)
	mux.HandleFunc("POST "+base+"{space}/search", s.workspaceSearch)
	mux.HandleFunc("GET "+base+"{space}/history", s.workspaceHistory)
	mux.HandleFunc("POST "+base+"{space}/sources", s.workspaceSources)
	mux.HandleFunc("POST "+base+"{space}/sources/bind", s.workspaceBindSources)
}

// Проверяем исходное удостоверение и у обработчика. Вход через сессию,
// локальное доверие, пропуск приложения или токен all не выдаёт членства.
func (s *Server) workspaceToken(w http.ResponseWriter, r *http.Request) *store.APIToken {
	w.Header().Set("Cache-Control", "no-store")
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.TLS == nil && !net.ParseIP(host).IsLoopback() {
		return nil
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || len(r.Header.Values("Authorization")) != 1 {
		return nil
	}
	// Identify также умеет входить по cookie. Здесь допустим только сам Bearer.
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	t, ok := s.eng.Store().TokenByValue(key)
	if !ok || !t.Revoked.IsZero() || len(t.Scopes) != 1 || t.Scopes[0] != store.WorkspaceScope {
		return nil
	}
	// Проверенное TLS-соединение, без доверия к заголовкам прокси. На
	// долгоживущем соединении срок сертификатов проверяется и после handshake.
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
		chain := r.TLS.VerifiedChains[0]
		now := time.Now()
		for _, cert := range chain {
			if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
				return nil
			}
		}
		fingerprint := sha256.Sum256(chain[0].Raw)
		t.WorkspaceCertificate = hex.EncodeToString(fingerprint[:])
	}
	return t
}

func workspaceDenied(w http.ResponseWriter) {
	http.Error(w, "Доступ к пространству закрыт.", http.StatusForbidden)
}

func workspaceInput(w http.ResponseWriter, r *http.Request, v any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		http.Error(w, "Нужен запрос JSON.", http.StatusUnsupportedMediaType)
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Проверьте поля запроса.", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) workspaceSelf(w http.ResponseWriter, r *http.Request) {
	m, err := s.eng.Store().WorkspaceSelf(s.workspaceToken(w, r))
	if err != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, m)
}

func (s *Server) workspaceGrant(w http.ResponseWriter, r *http.Request) {
	var g store.WorkspaceGrant
	if !workspaceInput(w, r, &g) {
		return
	}
	key, err := s.eng.Store().GrantWorkspace(s.workspaceToken(w, r), r.PathValue("space"), g)
	if err != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, map[string]string{"token": key})
}

func (s *Server) workspaceRevoke(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Account string `json:"account"`
	}
	if !workspaceInput(w, r, &v) {
		return
	}
	if err := s.eng.Store().RevokeWorkspace(s.workspaceToken(w, r), r.PathValue("space"), v.Account); err != nil {
		workspaceDenied(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workspaceBlocks(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Actions []workspace.Action `json:"actions"`
	}
	if !workspaceInput(w, r, &v) {
		return
	}
	if err := s.eng.Store().SetWorkspaceBlocks(s.workspaceToken(w, r), r.PathValue("space"), v.Actions); err != nil {
		workspaceDenied(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workspaceCheck(w http.ResponseWriter, r *http.Request) {
	var v struct {
		File   int64            `json:"file"`
		Action workspace.Action `json:"action"`
	}
	if !workspaceInput(w, r, &v) {
		return
	}
	t := s.workspaceToken(w, r)
	if t == nil {
		workspaceDenied(w)
		return
	}
	d, _ := s.eng.Store().WorkspaceDecision(t, r.PathValue("space"), v.File, v.Action)
	writeJSON(w, d)
}

func (s *Server) workspaceFile(w http.ResponseWriter, r *http.Request) {
	t := s.workspaceToken(w, r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		workspaceDenied(w)
		return
	}
	space := r.PathValue("space")
	st := s.eng.Store()
	digest := st.WorkspaceFileVersion(t, space, id, nil)
	if digest == "" {
		workspaceDenied(w)
		return
	}
	failed := func() { empty := ""; st.WorkspaceFileVersion(t, space, id, &empty); workspaceDenied(w) }
	a, err := st.AttachmentByID(id)
	if err != nil || a.SHA256 != digest {
		failed()
		return
	}
	data, err := s.eng.FileBytes(a)
	if err != nil {
		failed()
		return
	}
	// Внешнее хранилище могло отвечать долго. Сверяем версию и текущий
	// доступ повторно до отправки первого байта или имени файла.
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != digest {
		failed()
		return
	}
	if st.WorkspaceFileVersion(t, space, id, &actual) != digest {
		workspaceDenied(w)
		return
	}
	serveAttachment(w, a, data)
}

func (s *Server) workspaceSearch(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Query   string    `json:"query"`
		Vector  []float32 `json:"vector"`
		Related int64     `json:"related"`
	}
	t := s.workspaceToken(w, r)
	if t == nil {
		workspaceDenied(w)
		return
	}
	if !workspaceInput(w, r, &v) {
		return
	}
	v.Query = strings.TrimSpace(v.Query)
	if v.Related < 0 || (v.Related > 0) == (v.Query != "" || len(v.Vector) > 0) {
		http.Error(w, "Задайте поисковый запрос либо номер исходного факта.", 400)
		return
	}
	var score func([]byte) float64
	if len(v.Vector) > 0 {
		score = func(raw []byte) float64 {
			if len(raw) != 4*len(v.Vector) {
				return 0
			}
			sim := embed.Cosine(v.Vector, embed.DecodeVec(raw))
			if math.IsNaN(sim) || math.IsInf(sim, 0) {
				return 0
			}
			return sim
		}
	}
	hits, err := s.eng.Store().WorkspaceSearch(t, r.PathValue("space"), v.Query, score, v.Related)
	if err != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, hits)
}
func (s *Server) workspaceHistory(w http.ResponseWriter, r *http.Request) {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			http.Error(w, "Проверьте номер записи.", 400)
			return
		}
		before = n
	}
	records, err := s.eng.Store().WorkspaceHistory(s.workspaceToken(w, r), r.PathValue("space"), before)
	if err != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, records)
}
func (s *Server) workspaceSources(w http.ResponseWriter, r *http.Request) {
	var ref store.WorkspaceRef
	if !workspaceInput(w, r, &ref) {
		return
	}
	links, err := s.eng.Store().WorkspaceSources(s.workspaceToken(w, r), r.PathValue("space"), ref)
	if err != nil {
		workspaceDenied(w)
		return
	}
	writeJSON(w, links)
}

func (s *Server) workspaceBindSources(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Result  store.WorkspaceRef   `json:"result"`
		Sources []store.WorkspaceRef `json:"sources"`
	}
	if !workspaceInput(w, r, &v) {
		return
	}
	if err := s.eng.Store().BindWorkspaceSources(s.workspaceToken(w, r), r.PathValue("space"), v.Result, v.Sources); err != nil {
		workspaceDenied(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
