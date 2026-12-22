package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/netguard"
)

type deskImageIssue struct {
	reason string
	server string // только проверенное имя, без пути и параметров
}
type deskImageIssues map[string]deskImageIssue

func (issues deskImageIssues) message() string {
	counts := make(map[string]int)
	for _, issue := range issues {
		counts[issue.reason]++
	}
	var reasons []string
	for reason, count := range counts {
		if len(counts) > 1 && count > 1 {
			reason += fmt.Sprintf(" (×%d)", count)
		}
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	return strings.Join(reasons, ". ")
}

func internalImageServer(addr string, err error) string {
	if !errors.Is(err, netguard.ErrPrivateNetwork) {
		return ""
	}
	u, e := url.Parse(addr)
	if e != nil {
		return ""
	}
	return netguard.ImageServer(u)
}

type imagePermission struct {
	id     string
	issued time.Time
}

// Выбор не хранится между письмами. Опрос экрана не продлевает срок
// действия уже показанной команды.
func (o *deskImageOffer) actions(token string, now time.Time) []Action {
	if !o.attempted {
		return []Action{{Action: "desk_load_images", Target: token, Label: "Загрузить изображения"}}
	}
	servers := map[string]bool{}
	for _, issue := range o.issues {
		servers[issue.server] = true
	}
	var actions []Action
	if servers[""] {
		actions = append(actions, Action{Action: "desk_load_images", Target: token, Label: "Повторить"})
		delete(servers, "")
	}
	if o.permissions == nil {
		o.permissions = make(map[string]imagePermission)
	}
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		p := o.permissions[name]
		if p.id == "" || now.Sub(p.issued) > 5*time.Minute {
			p = imagePermission{rand.Text(), now}
			o.permissions[name] = p
		}
		actions = append(actions, Action{
			Action: "desk_load_images", Target: token + "." + p.id,
			Label: "Загрузить с " + name, Style: "primary", ConfirmOK: "Загрузить",
			Confirm: "Загрузить изображения с https://" + name + " только для этого письма? Продолжайте, если узнаёте сервер. Он может зафиксировать прочтение.",
		})
	}
	return actions
}

func (o *deskImageOffer) selectImages(id string, now time.Time) ([]string, string, error) {
	var name string
	if id != "" {
		for server, p := range o.permissions {
			if p.id == id && now.Sub(p.issued) <= 5*time.Minute {
				name = server
				delete(o.permissions, server)
				break
			}
		}
		if name == "" {
			return nil, "", fmt.Errorf("Подтвердите загрузку заново")
		}
	}
	var urls []string
	for _, addr := range o.urls {
		if o.images["remote:"+addr] == "" && o.issues[addr].server == name {
			urls = append(urls, addr)
		}
	}
	return urls, name, nil
}
