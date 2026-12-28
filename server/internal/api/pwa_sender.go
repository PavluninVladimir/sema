package api

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func (s *Server) handlePWASender(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.pwaOwner(w, r) {
		return
	}
	// Карточки справочника открывает сессия браузера. Локальный вход без
	// сессии и пропуски других клиентов для этого маршрута не подходят.
	if r.Header.Get("Authorization") != "" || s.auth.Identify(r).Kind != "session" {
		http.Error(w, "Откройте Сёму в браузере как владелец", http.StatusForbidden)
		return
	}
	if !pwaWrite(w, r) {
		return
	}
	var req struct {
		Op     string `json:"op"`
		Screen string `json:"screen"`
		Query  string `json:"query"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil || store.Strict(raw, &req, 2) != nil ||
		(req.Op != "sender_contact" && req.Op != "sender_photo") ||
		!pwaSenderScreen(req.Screen) || !pwaSenderKey(req.Query) {
		http.Error(w, "Откройте письмо и повторите запрос карточки отправителя.", http.StatusBadRequest)
		return
	}
	q := deskQuestion{Op: req.Op, Screen: req.Screen, Query: req.Query}
	writeJSON(w, s.pwaSenderInfo(r.Context(), q, s.eng.DeskMailConfigs()))
}

func pwaSenderKey(value string) bool {
	n, err := strconv.ParseUint(value, 36, 64)
	return err == nil && strconv.FormatUint(n, 36) == value
}

func pwaSenderScreen(screen string) bool {
	if len(screen) > 4200 || strings.ContainsAny(screen, "\x00\r\n") {
		return false
	}
	if code, ok := strings.CutPrefix(screen, mailClientScreen+"letter~"); ok {
		pos, err := parseClientPosition(code, true)
		return err == nil && pos.Account != "" && clientPosition(pos) == code
	}
	tail, ok := strings.CutPrefix(screen, deskLetters)
	if !ok {
		return false
	}
	parts := strings.SplitN(tail, "~", 3)
	if len(parts) != 3 {
		return false
	}
	offset, err := strconv.Atoi(parts[0])
	id, idErr := strconv.ParseInt(parts[1], 10, 64)
	return err == nil && offset >= 0 && offset <= 1<<30 && idErr == nil && id > 0 &&
		deskLetterAddress(offset, id, parts[2]) == screen
}
