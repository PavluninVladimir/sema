package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type profileStatus struct {
	Version        int
	Denied         bool `json:",omitempty"`
	AgentOffNotify int
	Mail           map[string]store.ProfileMailPreferences
	Gmail          []string
}

func (e *Engine) gmailProfileIdentity(account string) string {
	c := e.MailConf(account)
	if c.Username == "" || c.Auth != store.AuthGoogle && !strings.EqualFold(c.Host, "imap.gmail.com") {
		return ""
	}
	return digestModels([]byte("profile-gmail/v1:" + strings.ToLower(strings.TrimSpace(c.Username))))
}

func (e *Engine) serveProfileStatus(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	if ctx.Err() != nil || len(raw) != 0 {
		return nil, store.ErrFederation
	}
	if !e.ProfileAccessAllowed(peer) {
		return json.Marshal(profileStatus{Version: 1, Denied: true})
	}
	out := profileStatus{Version: 1, AgentOffNotify: e.store.SettingInt(agentOffNotifyDef), Mail: map[string]store.ProfileMailPreferences{}}
	links, err := e.store.MailLinks()
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if !l.Grant || !l.Bound || l.Peer != peer || l.Identity != e.mailIdentity(l.Account) || e.gmailProfileIdentity(l.Account) == "" {
			continue
		}
		c := e.MailConf(l.Account)
		out.Mail[l.Identity] = store.ProfileMailPreferences{Mode: c.Mode, SyncMode: c.SyncMode, SyncMinutes: c.SyncMinutes}
	}
	for _, a := range e.Accounts() {
		if identity := e.gmailProfileIdentity(a.Name); identity != "" && e.RequireMailSource(a.Name) == nil {
			out.Gmail = append(out.Gmail, identity)
		}
	}
	if !e.ProfileAccessAllowed(peer) {
		return json.Marshal(profileStatus{Version: 1, Denied: true})
	}
	return json.Marshal(out)
}

func (e *Engine) probeProfile(ctx context.Context, peer string) (profileStatus, error) {
	var status profileStatus
	if ctx.Err() != nil || e.NeedsBinding() || e.protectedProfile() || e.Federation().ProfileBinding(peer) == "" {
		return status, ErrProfileUnavailable
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, err := e.Federation().ModelRequest(probe, peer, "profile.status", nil)
	if err != nil || store.Strict(raw, &status, 8) != nil || status.Version != 1 {
		return profileStatus{}, ErrProfileUnavailable
	}
	if status.Denied {
		return profileStatus{}, ErrProfileDenied
	}
	for _, a := range e.Accounts() {
		identity := e.gmailProfileIdentity(a.Name)
		if identity != "" && slices.Contains(status.Gmail, identity) {
			canRun, err := e.store.CanRunSource("mail", a.Name)
			if err != nil {
				return profileStatus{}, ErrProfileUnavailable
			}
			if canRun {
				return profileStatus{}, errors.New("Gmail настроен на обоих устройствах. Сначала передайте загрузку этого ящика серверу")
			}
		}
	}
	return status, nil
}

// ProfileAccessDenied distinguishes an authenticated refusal from a lost link.
func (e *Engine) ProfileAccessDenied(ctx context.Context, peer string) bool {
	_, err := e.probeProfile(ctx, peer)
	return errors.Is(err, ErrProfileDenied)
}

func (e *Engine) syncProfileSettings(peer string, status profileStatus) {
	if n := status.AgentOffNotify; n >= 0 && n <= 86400 && n != e.store.SettingInt(agentOffNotifyDef) {
		_ = e.store.SaveSetting(agentOffNotifyDef, strconv.Itoa(n))
	}
	links, err := e.store.MailLinks()
	if err != nil {
		return
	}
	mail := map[string]store.ProfileMailPreferences{}
	for _, l := range links {
		prefs, ok := status.Mail[l.Identity]
		if ok && !l.Grant && l.Bound && l.Peer == peer && l.Identity == e.mailIdentity(l.Account) && e.gmailProfileIdentity(l.Account) != "" {
			mail[l.Account] = prefs
		}
	}
	_ = e.store.SyncProfileMailPreferences(peer, mail)
}
