package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"hash/maphash"
	"image"
	"image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

type deskSender struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Exchange bool   `json:"exchange"`
}

func senderKey(source deskSourceKey, email string) string {
	if !ews.SMTPAddress(email) {
		return ""
	}
	return strconv.FormatUint(maphash.Comparable(deskPageSeed, struct {
		Source deskSourceKey
		Email  string
	}{source, strings.ToLower(email)}), 36)
}

func newDeskSender(source deskSourceKey, name, email string) *deskSender {
	key := senderKey(source, email)
	if key == "" {
		return nil
	}
	return &deskSender{key, name, email, source.auth == store.AuthEWS}
}

// The requesting Desk supplies only a message and the opaque sender key.
// Don't use addresses, endpoints or image URLs supplied by a message body.
func (s *Server) senderInfo(ctx context.Context, q deskQuestion, boxes map[string]*store.MailConf) deskAnswer {
	var empty deskAnswer
	m, _ := s.assistLetter(q.Screen, boxes)
	if m == nil || q.Query == "" {
		return empty
	}
	return s.lookupSender(ctx, q, m.Account, m.FromAddr, boxes[m.Account])
}

func (s *Server) lookupSender(ctx context.Context, q deskQuestion, account, address string, conf *store.MailConf) deskAnswer {
	if (q.Op != "sender_contact" && q.Op != "sender_photo") || q.Query == "" ||
		conf == nil || conf.Auth != store.AuthEWS || senderKey(deskMailboxKey(account, conf), address) != q.Query {
		return deskAnswer{}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	contact, photo, err := s.eng.DeskSender(ctx, account, address, q.Op == "sender_photo")
	if err != nil {
		return deskAnswer{Status: "Справочник Exchange недоступен"}
	}
	if q.Op == "sender_contact" {
		if contact == nil {
			return deskAnswer{Status: "Контакт не найден в справочнике"}
		}
		return deskAnswer{Contact: contact}
	}
	return deskAnswer{Photo: senderJPEG(photo)}
}

func senderJPEG(raw []byte) string {
	if len(raw) == 0 || len(raw) > 384<<10 {
		return ""
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || kind != "jpeg" && kind != "png" || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 512 || cfg.Height > 512 {
		return ""
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}
