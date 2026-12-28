package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type signatureBook struct {
	Items []mail.Signature `json:"items"`
	New   int              `json:"new"`
	Reply int              `json:"reply"`
}

const forwardedMailDivider = "\n\n---------- Пересылаемое письмо ----------\n"

func (s *Server) signatureKey(name string) string {
	acc, _ := mailAccountByName(s.eng.Accounts(), name)
	return fmt.Sprintf("mail.signatures.%x", sha256.Sum256([]byte(name+"\x00"+acc.Username)))
}
func (s *Server) signatureBook(name string) signatureBook {
	var b signatureBook
	if err := json.Unmarshal([]byte(s.eng.Store().SecretSetting(s.signatureKey(name), "{}")), &b); err != nil || b.Items == nil {
		return signatureBook{Items: []mail.Signature{}}
	}
	return b
}
func (s *Server) signatureSettings(name string) Component {
	data, _ := json.Marshal(s.signatureBook(name))
	return Component{Type: "form", ID: "signature-editor", Detail: string(data), Submit: &Action{Action: "desk_mail_signature", Target: name, Label: "Сохранить"}}
}
func (b signatureBook) pick(isNew bool) (string, string) {
	i := b.Reply
	if isNew {
		i = b.New
	}
	if i <= 0 || i > len(b.Items) {
		return "", ""
	}
	sig := b.Items[i-1]
	data, _ := json.Marshal(sig)
	return string(data), sig.Text
}

func newMailSignature(part string, draft store.MailDraft) bool {
	if part != "draft" {
		return part == "new"
	}
	return draft.Content.InReplyTo == "" && !strings.Contains(draft.Content.Text, forwardedMailDivider)
}

func (s *Server) resolveDraftSignature(draft store.MailDraft, req actionRequest, account, body string) (string, error) {
	// The signature in a forwarded original belongs to the quoted content.
	if strings.Contains(draft.Content.Text, forwardedMailDivider) {
		body, _, _ = strings.Cut(body, forwardedMailDivider)
	}
	previousAccount, previous := draft.Account, draft.Content.Signature
	if draft.Revision == 0 {
		if acc, ok := mailAccountByName(s.eng.Accounts(), previousAccount); !ok || s.eng.MailboxReadOnly(acc.Name) {
			for _, acc := range s.eng.Accounts() {
				if !s.eng.MailboxReadOnly(acc.Name) {
					previousAccount = acc.Name
					break
				}
			}
		}
		part, _, _ := strings.Cut(strings.TrimPrefix(req.Screen, mailClientScreen), "~")
		previous, _ = s.signatureBook(previousAccount).pick(newMailSignature(part, draft))
	}
	var prior mail.Signature
	if previous != "" {
		prior, _ = mail.ParseSignature(previous)
	}
	raw, submitted := req.Params["signature"]
	if !submitted && draft.Account == account {
		raw = draft.Content.Signature
	}
	var selected mail.Signature
	if raw != "" {
		var err error
		selected, err = mail.ParseSignature(raw)
		if err != nil {
			return "", err
		}
		// A saved snapshot remains usable for its mailbox even if the signature
		// book has changed. A different mailbox must supply its own signature.
		if start, _ := selected.TextRange(body); start < 0 {
			raw = ""
		} else if !(draft.Revision > 0 && draft.Account == account && selected == prior) {
			found := false
			for _, candidate := range s.signatureBook(account).Items {
				if candidate == selected {
					found = true
					break
				}
			}
			if !found {
				return "", fmt.Errorf("Проверьте подпись: она не относится к выбранному ящику")
			}
		}
	}
	if previousAccount != account && (raw == "" || selected.TextLF() != prior.TextLF()) {
		if start, _ := prior.TextRange(body); start >= 0 {
			return "", fmt.Errorf("Замените или удалите подпись прежнего ящика")
		}
	}
	if raw != "" {
		data, _ := json.Marshal(selected)
		raw = string(data)
	}
	return raw, nil
}

func (s *Server) saveDeskSignatures(name, raw string) error {
	var b signatureBook
	if len(raw) > 2<<20 || json.Unmarshal([]byte(raw), &b) != nil || b.Items == nil || len(b.Items) > 16 || b.New < 0 || b.Reply < 0 || b.New > len(b.Items) || b.Reply > len(b.Items) {
		return fmt.Errorf("Проверьте выбранные подписи. Допустимо до 16 подписей и 2 МБ на ящик")
	}
	names := map[string]bool{}
	for i := range b.Items {
		sig := &b.Items[i]
		sig.Name = strings.TrimSpace(sig.Name)
		if err := sig.Validate(); err != nil {
			return err
		}
		key := strings.ToLower(sig.Name)
		if names[key] {
			return fmt.Errorf("Дайте каждой подписи своё название")
		}
		names[key] = true
	}
	data, _ := json.Marshal(b)
	if len(data) > 2<<20 {
		return fmt.Errorf("Общий размер подписей превышает 2 МБ")
	}
	return s.eng.Store().SetSecretSetting(s.signatureKey(name), string(data))
}
