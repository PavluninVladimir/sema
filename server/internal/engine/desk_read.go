package engine

import (
	"context"
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"strings"
	"time"
)

func (e *Engine) deskExchange(kind, name string, run func(context.Context, *ews.Client) error) error {
	if _, err := e.mailClientAccount(name, false); err != nil {
		return err
	}
	acct, err := e.ewsUse(kind, name)
	if err != nil {
		return err
	}
	c, err := ews.NewClient(ews.Config{URL: acct.EWSURL, Login: acct.Username, Password: acct.IMAPPassword(), Auth: acct.EWSAuth, CAFile: acct.EWSCA,
		BeforeRequest: func() error { return RequireSource(e.store, kind, acct.Name) },
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	err = run(ctx, c)
	if errors.Is(err, ews.ErrLoginRefused) {
		e.ewsResult(acct, err)
	}
	return err
}
func (e *Engine) DeskReadLetter(pos MailPosition, entry mail.FolderEntry) (mail.FolderMessage, error) {
	var msg mail.FolderMessage
	if entry.ExchangeID != "" && entry.UID == pos.UID {
		err := e.deskExchange("mail", pos.Account, func(ctx context.Context, c *ews.Client) error {
			b, files, err := c.DeskRead(ctx, entry.ExchangeID)
			if err != nil {
				return err
			}
			if b.Type == "" && b.Text == "" && len(files) == 0 {
				return nil
			}
			if len(b.Text) > 1<<20 {
				return nil
			}
			msg.FolderEntry = entry
			if strings.EqualFold(b.Type, "HTML") {
				msg.Body = mail.RichBody{HTML: b.Text, Text: mail.TextFromHTML(b.Text)}
			} else {
				msg.Body.Text = b.Text
			}
			for _, f := range files {
				name := f.Name
				if name == "" {
					if mail.SignedPart(name, f.Type) {
						name = "smime.p7m"
					} else {
						name = "Вложение"
					}
				}
				cid := mail.ContentID(f.CID)
				msg.Parts = append(msg.Parts, mail.DeskPart{ID: f.ID.ID, Name: name, Type: f.Type, CID: cid, Location: f.Location, Size: f.Size, Inline: f.Inline})
				msg.FileNames = append(msg.FileNames, name)
			}
			msg.Body.ShowCalendarReply("")
			msg.Body.HTML = mail.BindLetterImages(msg.Body.HTML, "", msg.Parts)
			refs := mail.ReferencedImages(msg.Body.HTML)
			for i, p := range msg.Parts {
				if refs[p.CID] {
					msg.Parts[i].Inline = true
				}
			}
			if len(msg.Parts) == 1 && mail.SignedPart(msg.Parts[0].Name, msg.Parts[0].Type) && strings.TrimSpace(msg.Body.Text) == "" {
				part := msg.Parts[0]
				if part.Size > mail.MaxSignedBytes {
					msg.SignedTooLarge()
				} else {
					data, _ := c.DeskFiles(ctx, []string{part.ID}, mail.MaxSignedBytes)
					msg.ReadSigned(data[part.ID])
				}
			}
			return nil
		})
		if err == nil && msg.UID != 0 {
			return msg, nil
		}
		if err != nil && !ews.IsCode(err, "ErrorInvalidRequest") && !ews.IsCode(err, "ErrorInvalidPropertyRequest") && !ews.IsCode(err, "ErrorInvalidPropertyForOperation") {
			return msg, err
		}
	}
	if _, err := e.mailClientAccount(pos.Account, false); err != nil {
		return msg, err
	}
	sess, err := e.DialMailbox(pos.Account)
	if err != nil {
		return msg, err
	}
	defer sess.Close()
	return sess.DeskOpen(pos.Folder, pos.UID, pos.Validity)
}
func (e *Engine) DeskExchangeFiles(name string, ids []string, budget int) (map[string][]byte, error) {
	return e.deskExchangeFiles("mail", name, ids, budget)
}

func (e *Engine) DeskMeetingFiles(name string, ids []string, budget int) (map[string][]byte, error) {
	return e.deskExchangeFiles("calendar", name, ids, budget)
}

func (e *Engine) deskExchangeFiles(kind, name string, ids []string, budget int) (map[string][]byte, error) {
	var bodies map[string][]byte
	err := e.deskExchange(kind, name, func(ctx context.Context, c *ews.Client) error {
		var err error
		bodies, err = c.DeskFiles(ctx, ids, budget)
		return err
	})
	if err == nil && len(bodies) == 0 {
		err = fmt.Errorf("вложение недоступно")
	}
	return bodies, err
}
