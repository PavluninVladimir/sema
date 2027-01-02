package engine

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/managedcode"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/google/uuid"
)

const (
	fullProfileOperation = "profile.full"
	fullProfileSetting   = "profile.full_state"
)

var (
	errFullProfileGrant     = errors.New("Сервер не разрешил полное управление для этого подключения")
	errFullProfileData      = errors.New("Не удалось синхронизировать данные профиля")
	errFullProfileOwnership = errors.New("Удаление заблокировано: происхождение данных не подтверждено или копия изменилась")
	errFullProfileLimit     = errors.New("Часть данных превышает предел передачи")
)

type fullProfileState struct {
	Peer, Binding, GrantCipher, Session          string
	SourceWorkspace, SourceNode, TargetWorkspace string
	Grant                                        string `json:"-"`
	BaseCipher                                   string
	CodeRevision, CodeWorkRevision               string
	Roots                                        []string
	ReturnDigest, ReturnProofCipher              string
	ReturnPrepared, Released                     bool
}

type fullProfileControl struct {
	runMu    sync.Mutex
	uiEpoch  atomic.Uint64
	applyMu  sync.Mutex
	stream   profileStream
	init     sync.Once
	mu       sync.Mutex
	status   string
	codeScan time.Time
	codeKey  string
	code     managedcode.Manifest
	chunkAt  int
}

type fullProfileRequest struct {
	Version                                      int
	Op, Grant, Group, Base, Revision             string
	SourceWorkspace, SourceNode, TargetWorkspace string
	GroupData                                    json.RawMessage
	Mail                                         []string
	Proof                                        map[string]string
	Code                                         *managedcode.Manifest
	Hashes                                       []string
	Chunks                                       []fullProfileChunk
}

type fullProfileReply struct {
	Version         int
	Grant, Error    string
	TargetWorkspace string
	Revisions       map[string]string
	GroupData       json.RawMessage
	CodeRevision    string
	Missing         []string
	Code            *managedcode.Manifest
	Chunks          []fullProfileChunk
}

// FullProfileStatus is local UI state. A saved opt-in does not imply a
// successful transfer or even a current grant.
func (e *Engine) FullProfileReturnPending() bool {
	return e.fullProfileState().ReturnDigest != ""
}

func (e *Engine) FullProfileStatus() (bool, string) {
	e.fullProfile.mu.Lock()
	defer e.fullProfile.mu.Unlock()
	s := e.fullProfileState()
	if s.Grant == "" {
		return false, "Полная синхронизация выключена"
	}
	if s.ReturnDigest != "" {
		return true, "Ожидает подтверждения возврата"
	}
	if e.fullProfile.status == "" {
		return true, "Ожидает синхронизации"
	}
	return true, e.fullProfile.status
}

func (e *Engine) fullProfileStatus(text string) {
	e.fullProfile.mu.Lock()
	changed := e.fullProfile.status != text
	e.fullProfile.status = text
	e.fullProfile.mu.Unlock()
	if changed {
		e.live.changed("settings:devices")
	}
}

func (e *Engine) FullProfileRoots() ([]string, error) {
	return managedcode.BoundRoots(e.DataDir())
}

func (e *Engine) FullProfileAvailableRoots() ([]string, error) {
	return managedcode.AvailableRoots(e.DataDir())
}

func (e *Engine) fullProfileState() fullProfileState {
	var s fullProfileState
	if err := json.Unmarshal([]byte(e.store.Setting(fullProfileSetting, "{}")), &s); err != nil {
		return fullProfileState{}
	}
	if secret.Encrypted(s.GrantCipher) {
		s.Grant = e.store.Open(s.GrantCipher)
	}
	return s
}

func (e *Engine) saveFullProfile(s fullProfileState) error {
	if s.Grant == "" {
		s.GrantCipher = ""
	} else if s.GrantCipher == "" {
		s.GrantCipher = e.store.Seal(s.Grant)
		if !secret.Encrypted(s.GrantCipher) {
			return errFullProfileData
		}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return e.store.SetSetting(fullProfileSetting, string(raw))
}

func (e *Engine) fullProfileCurrent(s fullProfileState) bool {
	current := e.fullProfileState()
	workspace, node, err := e.store.FullProfileOrigin()
	return err == nil && workspace != "" && workspace == s.SourceWorkspace && node == s.SourceNode &&
		s.Grant != "" && current.Grant == s.Grant && current.Session == s.Session && current.Peer == s.Peer && current.Binding == s.Binding &&
		e.SelectedProfilePeer() == s.Peer && e.Federation().ProfileBinding(s.Peer) == s.Binding &&
		!e.protectedProfile() && !e.NeedsBinding()
}

func (e *Engine) AllowFullProfile(peer string, allow bool, mail ...string) error {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if e.store.IsSourceDesk() || allow && (!e.profilePolicyAllowsAccess() || !e.Federation().FullProfileUIAvailable(peer)) {
		return store.ErrFederation
	}
	f := e.Federation()
	if err := f.SetFullProfileGrant(peer, allow); err != nil {
		return err
	}
	if allow {
		binding := f.ProfileBinding(peer)
		if err := e.adoptFullProfileMail(peer, mail); err != nil {
			_ = f.SetFullProfileGrant(peer, false)
			return err
		}
		if err := e.store.CaptureOwnedPersonalProfile(peer, binding); err != nil {
			_ = f.SetFullProfileGrant(peer, false)
			return err
		}
		code, err := e.fullProfileCodeStore(peer, f.ProfileBinding(peer))
		if err == nil {
			err = code.ResetAfterPurge()
		}
		if err != nil {
			_ = f.SetFullProfileGrant(peer, false)
			return err
		}
	}
	e.live.changed("settings:agents", "settings:devices")
	return nil
}

func (e *Engine) EnableFullProfile(ctx context.Context, peer string, roots []string, mail ...string) error {
	if !e.fullProfile.runMu.TryLock() {
		return errors.New("Дождитесь окончания текущей синхронизации")
	}
	defer e.fullProfile.runMu.Unlock()
	if peer == "" || peer != e.RemoteProfilePeer() || peer != e.SelectedProfilePeer() || e.NeedsBinding() {
		return ErrProfileUnavailable
	}
	bound, err := e.FullProfileAvailableRoots()
	if err != nil {
		return err
	}
	roots = slices.Clone(roots)
	sort.Strings(roots)
	for i, root := range roots {
		if !slices.Contains(bound, root) || i > 0 && roots[i-1] == root {
			return store.ErrFederation
		}
	}
	binding := e.Federation().ProfileBinding(peer)
	if binding == "" {
		return store.ErrFederation
	}
	previous := e.fullProfileState()
	if previous.ReturnDigest != "" {
		return errFullProfileReturn
	}
	if !previous.Released && previous.Peer != "" && (previous.Peer != peer || previous.Binding != binding) {
		return errors.New("У этого профиля уже есть другая пара полной синхронизации")
	}
	reply, err := e.exchangeFullProfile(ctx, peer, fullProfileRequest{Op: "grant"}, nil)
	if err != nil {
		return err
	}
	actualMail, err := e.FullProfileMailAddresses(peer)
	if err != nil || !sameFullProfileMail(mail, actualMail) {
		return errors.New("Список уже переданных ящиков изменился. Откройте карточку профиля заново.")
	}
	source, node, err := e.store.EnsureFullProfileOrigin()
	if err != nil || source == "" || node == "" || source == reply.TargetWorkspace || reply.TargetWorkspace == "" {
		return store.ErrFederation
	}
	if _, err := e.exchangeFullProfile(ctx, peer, fullProfileRequest{Op: "activate", Grant: reply.Grant,
		SourceWorkspace: source, SourceNode: node, TargetWorkspace: reply.TargetWorkspace, Mail: mail}, nil); err != nil {
		return err
	}
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if e.SelectedProfilePeer() != peer || e.Federation().ProfileBinding(peer) != binding {
		return store.ErrFederation
	}
	s := e.fullProfileState()
	if s.Released {
		s = fullProfileState{}
	}
	if s.Peer != "" && (s.Peer != peer || s.Binding != binding) {
		return errors.New("У этого профиля уже есть другая пара полной синхронизации")
	}
	s.Peer, s.Binding = peer, binding
	s.SourceWorkspace, s.SourceNode, s.TargetWorkspace = source, node, reply.TargetWorkspace
	s.Grant, s.Roots, s.Session = reply.Grant, roots, uuid.NewString()
	s.GrantCipher = ""
	if s.Grant == "" {
		return errFullProfileGrant
	}
	if err := e.saveFullProfile(s); err != nil {
		return err
	}
	e.fullProfileStatus("Ожидает синхронизации")
	return nil
}

func (e *Engine) DisableFullProfile() error {
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	return e.disableFullProfileLocked()
}

func (e *Engine) disableFullProfileLocked() error {
	s := e.fullProfileState()
	if s.Grant == "" {
		return nil
	}
	if s.ReturnDigest != "" {
		return errFullProfileReturn
	}
	s.Grant, s.Session = "", ""
	if err := e.saveFullProfile(s); err != nil {
		return err
	}
	e.fullProfileStatus("Полная синхронизация выключена")
	return nil
}

func (e *Engine) exchangeFullProfile(ctx context.Context, peer string, req fullProfileRequest, allowed func() bool) (fullProfileReply, error) {
	var reply fullProfileReply
	req.Version = 1
	if req.Op != "grant" && req.Op != "activate" {
		state := e.fullProfileState()
		req.SourceWorkspace, req.SourceNode, req.TargetWorkspace = state.SourceWorkspace, state.SourceNode, state.TargetWorkspace
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return reply, err
	}
	if len(raw) > profileMaxPayload {
		return reply, errFullProfileLimit
	}
	frameGrant := req.Grant
	if req.Op == "finish-return" {
		frameGrant = ""
	}
	raw, err = e.requestProfileFrames(ctx, peer, fullProfileOperation, frameGrant, raw, allowed)
	if err != nil {
		return reply, err
	}
	if err := store.Strict(raw, &reply, 32); err != nil || reply.Version != 1 {
		return reply, ErrProfileTransport
	}
	switch reply.Error {
	case "":
		return reply, nil
	case "grant":
		return reply, errFullProfileGrant
	case "conflict":
		return reply, store.ErrFullProfileConflict
	case "limit":
		return reply, errFullProfileLimit
	case "ownership":
		return reply, errFullProfileOwnership
	case "mail":
		return reply, errors.New("Стороны подтвердили разный состав переданных ящиков")
	default:
		return reply, errFullProfileData
	}
}

func (e *Engine) receiveFullProfile(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	e.fullProfile.init.Do(func() { e.fullProfile.stream.handler = e.handleFullProfile })
	chunk := profileChunk(e.Federation().Limit("bytes"))
	var frame profileFrame
	if len(raw) > (chunk+2)/3*4+512 || store.Strict(raw, &frame, 4) != nil {
		return nil, store.ErrFederation
	}
	finishing := false
	if frame.Grant == "" {
		var req fullProfileRequest
		if frame.Pull || frame.Offset != 0 || frame.Total != len(frame.Data) ||
			store.Strict(frame.Data, &req, 4) != nil || (req.Op != "grant" && req.Op != "finish-return") {
			return nil, store.ErrFederation
		}
		finishing = req.Op == "finish-return"
	}
	allowed := func(peer string) bool {
		if !e.profilePolicyAllowsAccess() || !e.Federation().ProfileAllowed(peer) {
			return false
		}
		if finishing {
			return true
		}
		return frame.Grant == "" || e.Federation().FullProfileGrant(peer) == frame.Grant
	}
	if !allowed(peer) {
		return json.Marshal(profileReply{Denied: true})
	}
	reply, err := e.fullProfile.stream.receive(ctx, peer, raw, chunk, time.Now(), allowed)
	if err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

func (e *Engine) handleFullProfile(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	var req fullProfileRequest
	if store.Strict(raw, &req, 32) != nil || req.Version != 1 {
		return nil, store.ErrFederation
	}
	e.fullProfile.applyMu.Lock()
	defer e.fullProfile.applyMu.Unlock()
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if ctx.Err() != nil || !e.profilePolicyAllowsAccess() {
		return nil, store.ErrFederation
	}
	reply := fullProfileReply{Version: 1}
	grant := e.Federation().FullProfileGrant(peer)
	switch {
	case req.Op == "finish-return":
		if e.Federation().FullProfileWorkspaceBound(peer, req.SourceWorkspace, req.SourceNode, req.TargetWorkspace) {
			reply.Error = e.finishFullProfileReturn(peer, req)
		} else {
			reply.Error = "grant"
		}
	case grant == "":
		reply.Error = "grant"
	case req.Op == "grant":
		reply.Grant = grant
		reply.TargetWorkspace, _ = e.store.FullProfileWorkspace()
	case req.Grant != grant:
		reply.Error = "grant"
	case req.Op == "activate":
		mail, err := e.FullProfileMailAddresses(peer)
		if err != nil || !sameFullProfileMail(req.Mail, mail) {
			reply.Error = "mail"
		} else if err := e.Federation().BindFullProfileWorkspace(peer, req.SourceWorkspace, req.SourceNode, req.TargetWorkspace); err != nil {
			reply.Error = "grant"
		} else if err := e.store.CaptureOwnedPersonalProfile(peer, e.Federation().ProfileBinding(peer)); err != nil {
			reply.Error = "ownership"
		}
	case !e.Federation().FullProfileWorkspaceBound(peer, req.SourceWorkspace, req.SourceNode, req.TargetWorkspace):
		reply.Error = "grant"
	case req.Op == "prepare-return":
		reply.Error = e.prepareFullProfileReturn(peer, req)
	case e.Federation().FullProfileReturning(peer):
		reply.Error = "grant"
	default:
		err := e.applyFullProfileRequest(ctx, peer, req, &reply)
		switch {
		case errors.Is(err, store.ErrFullProfileConflict):
			reply.Error = "conflict"
		case errors.Is(err, errFullProfileLimit):
			reply.Error = "limit"
		case err != nil:
			reply.Error = "data"
		}
	}
	return json.Marshal(reply)
}

func (e *Engine) applyFullProfileRequest(ctx context.Context, peer string, req fullProfileRequest, reply *fullProfileReply) error {
	switch req.Op {
	case "revisions":
		var err error
		reply.Revisions, err = e.fullProfileRevisions()
		return err
	case "read":
		snapshot, err := e.fullProfileGroup(req.Group)
		if err != nil {
			return err
		}
		revisions := snapshot.Revisions()
		if req.Group == "" || revisions[req.Group] != req.Revision {
			return store.ErrFullProfileConflict
		}
		reply.GroupData = snapshot.Groups[req.Group]
		if reply.GroupData == nil {
			reply.GroupData = json.RawMessage("null")
		}
		if len(reply.GroupData) > profileMaxPayload-1024 {
			return errFullProfileLimit
		}
		return nil
	case "sync-personal":
		if _, enabled := e.Federation().PersonalChannel(peer); !enabled {
			return nil
		}
		return e.Federation().PushPersonal(ctx, peer)
	case "pause-mail":
		return e.pauseFullProfileMail(peer, req.Mail)
	case "write":
		if req.Group == "" || len(req.GroupData) == 0 {
			return store.ErrFederation
		}
		return e.applyFullProfileOwnedGroup(peer, e.Federation().ProfileBinding(peer), req.Group, req.Base, req.GroupData)
	case "code.head", "code.missing", "code.chunks", "code.commit", "code.manifest", "code.download":
		return e.handleFullProfileCode(peer, req, reply)
	}
	return store.ErrFederation
}

func (e *Engine) runFullProfile(ctx context.Context) {
	if !e.store.IsSourceDesk() {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.fullProfile.runMu.Lock()
			if s := e.fullProfileState(); s.Grant != "" && s.ReturnDigest == "" {
				e.fullProfileStatus(e.syncFullProfile(ctx, s))
			}
			e.fullProfile.runMu.Unlock()
		}
	}
}

func (e *Engine) syncFullProfile(ctx context.Context, state fullProfileState) string {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if !e.fullProfileCurrent(state) || !e.Federation().ProfilePeerOnline(state.Peer) {
		return "Ожидает подключения · копия на Mac доступна"
	}
	exchange := func(req fullProfileRequest) (fullProfileReply, error) {
		req.Grant = state.Grant
		return e.exchangeFullProfile(ctx, state.Peer, req, func() bool { return e.fullProfileCurrent(state) })
	}
	baseline, err := e.fullProfileBaseline(state)
	if err != nil {
		return err.Error()
	}
	remote, err := exchange(fullProfileRequest{Op: "revisions"})
	if err != nil {
		return err.Error()
	}
	revisions, err := e.fullProfileRevisions()
	if err != nil {
		return errFullProfileData.Error()
	}
	groups := make(map[string]bool)
	for _, set := range []map[string]string{baseline, revisions, remote.Revisions} {
		for group := range set {
			groups[group] = true
		}
	}
	var order []string
	for group := range groups {
		order = append(order, group)
	}
	sort.Strings(order)
	base := make(map[string]string, len(groups))
	conflict := false
	var firstError error
	for _, group := range order {
		before, ours, theirs := baseline[group], revisions[group], remote.Revisions[group]
		switch {
		case theirs == ours:
			base[group] = ours
		case theirs == before:
			err = e.pushFullProfileGroup(group, before, ours, exchange)
			if err == nil {
				base[group] = ours
			}
		case ours == before:
			err = e.pullFullProfileGroup(state, group, before, theirs, exchange)
			if err == nil {
				base[group] = theirs
			}
		default:
			err = store.ErrFullProfileConflict
		}
		if err != nil {
			base[group] = before
			switch {
			case errors.Is(err, store.ErrFullProfileConflict):
				conflict = true
			case errors.Is(err, errFullProfileLimit), errors.Is(err, errFullProfileData):
				if firstError == nil {
					firstError = err
				}
			default:
				firstError = err
			}
			if !errors.Is(err, store.ErrFullProfileConflict) && !errors.Is(err, errFullProfileLimit) &&
				!errors.Is(err, errFullProfileData) {
				break
			}
		}
		err = nil
	}
	// A failed later group leaves earlier acknowledgements usable. Groups
	// that were not visited retain their old common revision.
	e.profileBackend.mu.Lock()
	if !e.fullProfileCurrent(state) {
		e.profileBackend.mu.Unlock()
		return "Полная синхронизация остановлена"
	}
	next := maps.Clone(baseline)
	for group, revision := range base {
		if revision == "" {
			delete(next, group)
		} else {
			next[group] = revision
		}
	}
	var saveErr error
	if !maps.Equal(next, baseline) {
		raw, _ := json.Marshal(next)
		state.BaseCipher = e.store.Seal(string(raw))
		if !secret.Encrypted(state.BaseCipher) {
			saveErr = errFullProfileData
		} else {
			saveErr = e.saveFullProfile(state)
		}
	}
	e.profileBackend.mu.Unlock()
	if saveErr != nil {
		return errFullProfileData.Error()
	}
	if firstError != nil {
		if conflict {
			return "Конфликт синхронизации · обе версии сохранены · " + firstError.Error()
		}
		return firstError.Error()
	}
	codeStatus := e.syncFullProfileCode(ctx, state, exchange)
	if conflict {
		return "Конфликт синхронизации · обе версии сохранены"
	}
	if codeStatus != "" {
		return codeStatus
	}
	return "Данные синхронизированы"
}

func (e *Engine) pullFullProfileGroup(state fullProfileState, group, before, theirs string, exchange fullProfileExchange) error {
	reply, err := exchange(fullProfileRequest{Op: "read", Group: group, Revision: theirs})
	if err != nil {
		return err
	}
	snapshot := store.FullProfileSnapshot{Groups: map[string]json.RawMessage{group: reply.GroupData}}
	if len(reply.GroupData) == 0 || snapshot.Revisions()[group] != theirs {
		return errFullProfileData
	}
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if !e.fullProfileCurrent(state) {
		return store.ErrFederation
	}
	return e.applyFullProfileGroup(group, before, reply.GroupData)
}

func (e *Engine) pushFullProfileGroup(group, before, ours string, exchange fullProfileExchange) error {
	snapshot, err := e.fullProfileGroup(group)
	if err != nil {
		return errFullProfileData
	}
	if snapshot.Revisions()[group] != ours {
		return store.ErrFullProfileConflict
	}
	payload := snapshot.Groups[group]
	if payload == nil {
		payload = json.RawMessage("null")
	}
	_, err = exchange(fullProfileRequest{Op: "write", Group: group, Base: before, GroupData: payload})
	return err
}

type fullProfileExchange func(fullProfileRequest) (fullProfileReply, error)

func sameFullProfileMail(left, right []string) bool {
	left, right = slices.Clone(left), slices.Clone(right)
	sort.Strings(left)
	sort.Strings(right)
	return slices.Equal(left, right)
}
