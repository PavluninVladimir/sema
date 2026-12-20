package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
)

// SendEWS отправляет письмо из ящика Exchange своего сервера: SMTP у
// такого ящика обычно закрыт, а EWS умеет отправить готовое письмо и сам
// кладёт копию в «Отправленные» — AppendSentCopy после него не нужен.
// Адресаты, которых нет в заголовках To и Cc, уходят скрытой копией.
func SendEWS(conf config.Mail, to []string, msg []byte) error {
	if len(to) == 0 {
		return fmt.Errorf("некому отправлять")
	}
	c, err := ews.NewClient(ews.Config{
		URL: conf.EWSURL, Login: conf.Username, Password: conf.IMAPPassword(),
		Auth: conf.EWSAuth, CAFile: conf.EWSCA,
	})
	if err != nil {
		return err
	}
	err = c.SendMIME(context.Background(), msg, hiddenRecipients(msg, to))
	var netErr interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) || isCut(err) {
		// запрос ушёл, а ответа нет: Exchange мог письмо и отправить
		return fmt.Errorf("%w: %v", ErrSMTPUnknown, err)
	}
	return err
}

// isCut — соединение оборвалось посреди обмена.
func isCut(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "read"
}

// hiddenRecipients — адресаты конверта, которых нет в заголовках письма.
func hiddenRecipients(msg []byte, to []string) []string {
	shown := map[string]bool{}
	if m, err := netmail.ReadMessage(bytes.NewReader(msg)); err == nil {
		for _, h := range []string{"To", "Cc"} {
			list, _ := m.Header.AddressList(h)
			for _, a := range list {
				shown[strings.ToLower(a.Address)] = true
			}
		}
	}
	var out []string
	for _, a := range to {
		if a = strings.TrimSpace(a); a != "" && !shown[strings.ToLower(a)] {
			out = append(out, a)
		}
	}
	return out
}
