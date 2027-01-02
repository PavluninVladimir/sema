package engine

import (
	"context"
	"errors"
	"sort"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errFullProfileMail = errors.New("Не удалось подтвердить остановку загрузки Gmail на сервере. Прежний маршрут сохранён")

func (e *Engine) fullProfileGmailLinks(peer string) ([]store.MailLink, error) {
	if peer == "" {
		return nil, errFullProfileMail
	}
	links, err := e.store.MailLinks()
	if err != nil {
		return nil, err
	}
	var out []store.MailLink
	for _, link := range links {
		if link.Peer != peer || link.Grant == e.store.IsSourceDesk() {
			continue
		}
		a, ok := e.accountByName(link.Account)
		if !ok {
			return nil, errFullProfileMail
		}
		conf := e.mailConfFor(a)
		if conf.Host != "imap.gmail.com" || conf.Auth != store.AuthAppPassword {
			continue
		}
		if !link.Bound || e.mailIdentity(link.Account) != link.Identity {
			return nil, errFullProfileMail
		}
		out = append(out, link)
	}
	return out, nil
}

func (e *Engine) fullProfileMailReturnIdentities(peer string) ([]string, error) {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return nil, err
	}
	identities := make([]string, 0, len(links))
	for _, link := range links {
		if link.Previous.Executor != "local" {
			return nil, errFullProfileMail
		}
		identities = append(identities, link.Identity)
	}
	sort.Strings(identities)
	return identities, nil
}

func (e *Engine) pauseFullProfileMail(peer string, identities []string) error {
	if e.store.IsSourceDesk() {
		return store.ErrFederation
	}
	if len(identities) == 0 {
		return nil
	}
	// Обычный проход загрузки держит этот замок до сохранения всех уже
	// полученных писем. Подтверждение паузы выдаём после завершения прохода.
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()

	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return errFullProfileMail
	}
	byIdentity := make(map[string]store.MailLink, len(links))
	for _, link := range links {
		if _, exists := byIdentity[link.Identity]; exists {
			return errFullProfileMail
		}
		byIdentity[link.Identity] = link
	}
	selected := make([]store.MailLink, 0, len(identities))
	for _, id := range identities {
		link, ok := byIdentity[id]
		if !ok {
			return errFullProfileMail
		}
		delete(byIdentity, id)
		selected = append(selected, link)
	}
	if err := e.store.PauseReturnedMailLinks(peer, selected); err != nil {
		return errFullProfileMail
	}
	return nil
}

func (e *Engine) syncFullProfileReturnedMail(ctx context.Context, peer string) error {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return err
	}
	for _, link := range links {
		if err := e.syncMailLinkPages(ctx, link, true); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) restoreFullProfileMail(peer string) error {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return err
	}
	if len(links) == 0 {
		return nil
	}
	if err := e.store.RestoreReturnedMailLinks(peer, links); err != nil {
		return err
	}
	for _, link := range links {
		e.mailControl.notices.Delete(link.Account)
	}
	e.TriggerPoll()
	return nil
}

// FullProfileMailAddresses показывает точное множество связанных Gmail,
// для которых обе стороны могут отдельно разрешить очистку копии.
func (e *Engine) FullProfileMailAddresses(peer string) ([]string, error) {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return nil, err
	}
	addresses := make([]string, 0, len(links))
	for _, link := range links {
		addresses = append(addresses, e.MailConf(link.Account).Username)
	}
	sort.Strings(addresses)
	return addresses, nil
}

func (e *Engine) adoptFullProfileMail(peer string, addresses []string) error {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	if e.store.IsSourceDesk() {
		return store.ErrFederation
	}
	if len(addresses) == 0 {
		return nil
	}
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return err
	}
	byAddress := make(map[string]store.MailLink, len(links))
	for _, link := range links {
		address := e.MailConf(link.Account).Username
		if _, exists := byAddress[address]; address == "" || exists {
			return store.ErrFederation
		}
		byAddress[address] = link
	}
	selected := make([]store.MailLink, 0, len(addresses))
	for _, address := range addresses {
		link, ok := byAddress[address]
		if !ok {
			return store.ErrFederation
		}
		delete(byAddress, address)
		selected = append(selected, link)
	}
	return e.store.AdoptFullProfileGmail(peer, e.Federation().ProfileBinding(peer), selected)
}

func (e *Engine) fullProfileGmailProof(peer string) (map[string]string, error) {
	e.mailControl.mu.Lock()
	defer e.mailControl.mu.Unlock()
	links, err := e.fullProfileGmailLinks(peer)
	if err != nil {
		return nil, err
	}
	return e.store.FullProfileGmailProof(links, e.FilesDir())
}
