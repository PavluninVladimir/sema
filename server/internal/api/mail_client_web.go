package api

import (
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func validateComposeFields(draft store.MailDraft) error {
	if len(draft.Subject) > 500 || len(draft.Content.Text) > 1<<20 ||
		strings.ContainsAny(draft.Subject, "\r\n\x00") {
		return fmt.Errorf("проверьте длину темы и текста письма")
	}
	for _, field := range []string{draft.Content.To, draft.Content.Cc, draft.Content.Bcc} {
		if len(field) > 8<<10 {
			return fmt.Errorf("список адресатов слишком длинный")
		}
	}
	total := 0
	if len(draft.Content.Files) > 32 {
		return fmt.Errorf("можно добавить до 32 вложений")
	}
	for _, file := range draft.Content.Files {
		total += len(file.Data)
		if total > mail.MaxOutgoingBytes || file.Name == "" || len(file.Name) > 250 ||
			strings.ContainsAny(file.Name, "\x00\r\n") {
			return fmt.Errorf("проверьте имена вложений и общий размер до 20 МиБ")
		}
	}
	return nil
}

func readMailComposeFiles(form *multipart.Form) ([]store.MailDraftFile, error) {
	if form == nil {
		return nil, nil
	}
	var files []store.MailDraftFile
	left := int64(mail.MaxOutgoingBytes)
	for _, h := range form.File["files"] {
		if h.Size > left || len(files) >= 32 {
			return nil, fmt.Errorf("можно добавить до 32 вложений общим размером до 20 МиБ")
		}
		f, err := h.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, left+1))
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		left -= int64(len(data))
		if left < 0 {
			return nil, fmt.Errorf("общий размер вложений превышает 20 МиБ")
		}
		files = append(files, store.MailDraftFile{Name: h.Filename, Data: data})
	}
	return files, nil
}

func (s *Server) handleMailDraftFile(w http.ResponseWriter, r *http.Request) {
	if !s.allowScreen(w, r, mailClientScreen) {
		return
	}
	id := r.PathValue("id")
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || !validMailDraftID(id) {
		http.NotFound(w, r)
		return
	}
	draft, err := s.eng.Store().MailDraft(id)
	if err != nil || index >= len(draft.Content.Files) {
		http.NotFound(w, r)
		return
	}
	f := draft.Content.Files[index]
	writeClientAttachment(w, f.Name, f.Data)
}

func (s *Server) handleIncomingClientFile(w http.ResponseWriter, r *http.Request) {
	if !s.allowScreen(w, r, mailClientScreen) {
		return
	}
	ref, err := parseClientPosition(r.PathValue("ref"), true)
	index, ixErr := strconv.Atoi(r.PathValue("index"))
	if err != nil || ixErr != nil || index < 0 {
		http.NotFound(w, r)
		return
	}
	var f *mail.Attachment
	token := r.URL.Query().Get("part")
	if s.auth.Identify(r).Kind == "desk" {
		f = s.localAttachment(ref, index, token)
	}
	if f != nil {
		w.Header().Set("Cache-Control", "no-store")
	} else if token != "" {
		f, err = s.deskExchangeAttachment(ref, index, token)
	} else {
		f, err = s.eng.ClientFolderAttachment(ref, index)
	}
	if err != nil || f == nil {
		http.Error(w, "вложение недоступно", http.StatusNotFound)
		return
	}
	writeClientAttachment(w, f.Filename, f.Data)
}

func writeClientAttachment(w http.ResponseWriter, name string, data []byte) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write(data)
}
