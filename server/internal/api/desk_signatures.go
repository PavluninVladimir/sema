package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"strings"
)

type signatureBook struct {
	Items []mail.Signature `json:"items"`
	New   int              `json:"new"`
	Reply int              `json:"reply"`
}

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
