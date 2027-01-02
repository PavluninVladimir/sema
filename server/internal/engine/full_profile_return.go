package engine

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/managedcode"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

var errFullProfileReturn = errors.New("Возврат не завершён. Повторите после восстановления связи или устранения конфликта.")

func (e *Engine) fullProfileBaseline(state fullProfileState) (map[string]string, error) {
	baseline := map[string]string{}
	if state.BaseCipher != "" {
		if !secret.Encrypted(state.BaseCipher) || json.Unmarshal([]byte(e.store.Open(state.BaseCipher)), &baseline) != nil || baseline == nil {
			return nil, errors.New("Не удалось открыть сохранённые ревизии профиля")
		}
	}
	return baseline, nil
}

func fullProfileRevisionDigest(revisions map[string]string) string {
	if revisions == nil {
		revisions = map[string]string{}
	}
	raw, _ := json.Marshal(revisions)
	return digestModels(raw)
}

func (e *Engine) prepareFullProfileReturn(peer string, req fullProfileRequest) string {
	f := e.Federation()
	if f.FullProfileReturnExpected(peer, req.Grant, req.Revision, req.Base) != "" {
		return ""
	}
	binding := f.ProfileBinding(peer)
	revisions, err := e.fullProfileRevisions()
	if err != nil {
		return "data"
	}
	if fullProfileRevisionDigest(revisions) != req.Revision {
		return "conflict"
	}
	for name, revision := range req.Proof {
		if !store.IsFullProfileCleanupProof(name) || len(revision) != 64 {
			return "data"
		}
		revisions[name] = revision
	}
	if err := e.store.CaptureOwnedPersonalProfile(peer, binding); err != nil {
		return "ownership"
	}
	if err := e.verifyFullProfileOwnedCleanup(peer, binding, revisions); err != nil {
		return "ownership"
	}
	code, err := e.fullProfileCodeStore(peer, binding)
	if err != nil {
		return "data"
	}
	if err := code.VerifyPurge(req.Base); err != nil {
		if errors.Is(err, managedcode.ErrPurgeConflict) {
			return "conflict"
		}
		return "data"
	}
	expected, _ := json.Marshal(revisions)
	if err := f.BeginFullProfileReturn(peer, req.Grant, req.Revision, req.Base, string(expected)); err != nil {
		return "grant"
	}
	e.fullProfile.uiEpoch.Add(1)
	e.profileStream.discard(peer)
	return ""
}

func (e *Engine) finishFullProfileReturn(peer string, req fullProfileRequest) string {
	f := e.Federation()
	if f.FullProfileReturned(peer, req.Grant) {
		return ""
	}
	if req.Grant == "" {
		return "grant"
	}
	pending := f.FullProfileReturnExpected(peer, req.Grant, req.Revision, req.Base)
	if pending == "" {
		return "grant"
	}
	binding := f.ProfileBinding(peer)
	var expected map[string]string
	if json.Unmarshal([]byte(pending), &expected) != nil || expected == nil {
		return "data"
	}
	code, err := e.fullProfileCodeStore(peer, binding)
	if err != nil {
		return "data"
	}
	if err := code.VerifyPurge(req.Base); err != nil {
		return "ownership"
	}
	if err := f.SetPersonalChannel(peer, false); err != nil {
		return "data"
	}
	if err := e.cleanupFullProfileOwned(peer, binding, expected); err != nil {
		return "ownership"
	}
	if err := code.Purge(req.Base); err != nil {
		return "data"
	}
	if err := f.FinishFullProfileReturn(peer, req.Grant); err != nil {
		return "grant"
	}
	return ""
}

func (e *Engine) returnFullProfile(ctx context.Context) error {
	e.fullProfile.runMu.Lock()
	defer e.fullProfile.runMu.Unlock()
	state := e.fullProfileState()
	if ctx.Err() != nil || !e.fullProfileCurrent(state) || !e.Federation().ProfilePeerOnline(state.Peer) {
		return errFullProfileReturn
	}
	exchange := func(req fullProfileRequest) (fullProfileReply, error) {
		req.Grant = state.Grant
		return e.exchangeFullProfile(ctx, state.Peer, req, func() bool { return e.fullProfileCurrent(state) })
	}
	if state.ReturnDigest == "" {
		var err error
		state, err = e.prepareLocalFullProfileReturn(ctx, state, exchange)
		if err != nil {
			return err
		}
	}
	if !state.ReturnPrepared {
		var proof map[string]string
		if !secret.Encrypted(state.ReturnProofCipher) || json.Unmarshal([]byte(e.store.Open(state.ReturnProofCipher)), &proof) != nil {
			return errFullProfileReturn
		}
		_, err := exchange(fullProfileRequest{Op: "prepare-return", Revision: state.ReturnDigest, Base: state.CodeRevision, Proof: proof})
		if err != nil {
			// A conflict or failed ownership check occurs before the server
			// enters cleanup. A lost reply keeps the same digest for retries.
			if errors.Is(err, store.ErrFullProfileConflict) || errors.Is(err, errFullProfileOwnership) {
				e.profileBackend.mu.Lock()
				if e.fullProfileCurrent(state) {
					state.ReturnDigest, state.ReturnProofCipher = "", ""
					err = errors.Join(err, e.saveFullProfile(state))
				}
				e.profileBackend.mu.Unlock()
			}
			return errors.Join(errFullProfileReturn, err)
		}
		e.profileBackend.mu.Lock()
		if !e.fullProfileCurrent(state) {
			e.profileBackend.mu.Unlock()
			return errFullProfileReturn
		}
		state.ReturnPrepared = true
		err = e.saveFullProfile(state)
		e.profileBackend.mu.Unlock()
		if err != nil {
			return err
		}
	}
	_, err := exchange(fullProfileRequest{Op: "finish-return", Revision: state.ReturnDigest, Base: state.CodeRevision})
	if err != nil {
		e.fullProfileStatus("Ожидает подтверждения возврата")
		return errors.Join(errFullProfileReturn, err)
	}

	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if !e.fullProfileCurrent(state) {
		return errFullProfileReturn
	}
	if err := e.Federation().SetPersonalChannel(state.Peer, false); err != nil {
		return err
	}
	if err := e.restoreFullProfileMail(state.Peer); err != nil {
		return err
	}
	state.Grant, state.GrantCipher, state.Session = "", "", ""
	state.ReturnDigest, state.ReturnProofCipher, state.BaseCipher = "", "", ""
	state.ReturnPrepared, state.Released = false, true
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := e.store.SaveReturnedFullProfile(string(raw)); err != nil {
		return err
	}
	e.profileBackend.epoch++
	e.setActiveProfileLocked("")
	return nil
}

func (e *Engine) prepareLocalFullProfileReturn(ctx context.Context, state fullProfileState, exchange fullProfileExchange) (fullProfileState, error) {
	identities, err := e.fullProfileMailReturnIdentities(state.Peer)
	if err != nil {
		return state, err
	}
	if len(identities) > 0 {
		if _, err := exchange(fullProfileRequest{Op: "pause-mail", Mail: identities}); err != nil {
			return state, err
		}
		if err := e.syncFullProfileReturnedMail(ctx, state.Peer); err != nil {
			return state, err
		}
	}
	if _, enabled := e.Federation().PersonalChannel(state.Peer); enabled {
		if err := e.Federation().PushPersonal(ctx, state.Peer); err != nil {
			return state, err
		}
		if _, err := exchange(fullProfileRequest{Op: "sync-personal"}); err != nil {
			return state, err
		}
	}
	e.fullProfile.codeScan = time.Time{}
	status := e.syncFullProfile(ctx, state)
	if !strings.HasPrefix(status, "Данные синхронизированы") {
		return state, errors.Join(errFullProfileReturn, errors.New(status))
	}
	proof, err := e.fullProfilePersonalProof()
	if err != nil {
		return state, err
	}
	gmailProof, err := e.fullProfileGmailProof(state.Peer)
	if err != nil {
		return state, err
	}
	if proof == nil {
		proof = make(map[string]string)
	}
	maps.Copy(proof, gmailProof)
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	state = e.fullProfileState()
	if !e.fullProfileCurrent(state) {
		return state, errFullProfileReturn
	}
	baseline, err := e.fullProfileBaseline(state)
	if err != nil {
		return state, err
	}
	revisions, err := e.fullProfileRevisions()
	if err != nil || fullProfileRevisionDigest(revisions) != fullProfileRevisionDigest(baseline) {
		return state, errors.Join(errFullProfileReturn, store.ErrFullProfileConflict)
	}
	proofJSON, err := json.Marshal(proof)
	if err != nil {
		return state, err
	}
	state.ReturnProofCipher = e.store.Seal(string(proofJSON))
	if !secret.Encrypted(state.ReturnProofCipher) {
		return state, errFullProfileReturn
	}
	state.ReturnDigest = fullProfileRevisionDigest(baseline)
	if err := e.saveFullProfile(state); err != nil {
		return state, err
	}
	e.setActiveProfileLocked("")
	return state, nil
}
