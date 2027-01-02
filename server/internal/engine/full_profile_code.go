package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/managedcode"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

const fullCodeBatchBytes = 1 << 20

type fullProfileChunk struct {
	Hash string
	Data []byte
}

func (e *Engine) fullProfileCodeStore(peer, binding string) (*managedcode.Store, error) {
	return managedcode.OpenManaged(e.DataDir(), peer, binding)
}

func (e *Engine) handleFullProfileCode(peer string, req fullProfileRequest, reply *fullProfileReply) error {
	binding := e.Federation().ProfileBinding(peer)
	if binding == "" {
		return store.ErrFederation
	}
	code, err := e.fullProfileCodeStore(peer, binding)
	if err != nil {
		return err
	}
	switch req.Op {
	case "code.head":
		manifest, err := code.Manifest()
		reply.CodeRevision = manifest.Revision
		return err
	case "code.missing":
		if len(req.Hashes) > 256 {
			return store.ErrFederation
		}
		for _, hash := range req.Hashes {
			if _, err := code.ReadChunk(hash); errors.Is(err, os.ErrNotExist) {
				reply.Missing = append(reply.Missing, hash)
			} else if err != nil {
				return err
			}
		}
		return nil
	case "code.chunks":
		size := 0
		for _, chunk := range req.Chunks {
			size += len(chunk.Data)
		}
		if len(req.Chunks) > 256 || size > fullCodeBatchBytes {
			return errFullProfileLimit
		}
		for _, chunk := range req.Chunks {
			if err := code.WriteChunk(chunk.Hash, chunk.Data); err != nil {
				return err
			}
		}
		return nil
	case "code.manifest", "code.download":
		manifest, err := code.Manifest()
		if err != nil {
			return err
		}
		if manifest.Revision != req.Revision || req.Revision == "" {
			return store.ErrFullProfileConflict
		}
		if req.Op == "code.manifest" {
			reply.Code = &manifest
			return nil
		}
		if len(req.Hashes) > 2 {
			return errFullProfileLimit
		}
		hashes := manifest.ChunkHashes()
		for _, hash := range req.Hashes {
			if !slices.Contains(hashes, hash) {
				return store.ErrFederation
			}
			data, err := code.ReadChunk(hash)
			if err != nil {
				return err
			}
			reply.Chunks = append(reply.Chunks, fullProfileChunk{Hash: hash, Data: data})
		}
		return nil
	case "code.commit":
		if req.Code == nil || req.Code.Revision == "" {
			return store.ErrFederation
		}
		result, err := code.Commit(req.Base, *req.Code)
		if result.Conflict {
			return store.ErrFullProfileConflict
		}
		reply.CodeRevision = result.Revision
		return err
	}
	return store.ErrFederation
}

func (e *Engine) syncFullProfileCode(ctx context.Context, state fullProfileState, exchange fullProfileExchange) string {
	if len(state.Roots) == 0 && state.CodeRevision == "" {
		return ""
	}
	hasRoots := func() bool {
		bound, err := e.FullProfileRoots()
		if err != nil {
			return false
		}
		for _, root := range state.Roots {
			if !slices.Contains(bound, root) {
				return false
			}
		}
		return true
	}
	if !hasRoots() {
		return "Состав привязанных папок изменился · подтвердите его заново"
	}
	wire := exchange
	exchange = func(req fullProfileRequest) (fullProfileReply, error) {
		if !hasRoots() {
			return fullProfileReply{}, errors.New("Состав привязанных папок изменился · подтвердите его заново")
		}
		return wire(req)
	}
	control := &e.fullProfile
	key, _ := json.Marshal(append([]string{state.Peer, state.Binding, state.Grant, state.Session}, state.Roots...))
	if control.codeKey != string(key) {
		control.codeKey = string(key)
		control.code = managedcode.Manifest{}
		control.codeScan = time.Time{}
		control.chunkAt = 0
	}
	code, err := e.fullProfileCodeStore(state.Peer, state.Binding)
	if err != nil {
		return "Не удалось открыть хранилище кода"
	}
	if control.code.Revision == "" || control.code.Revision == state.CodeWorkRevision && time.Since(control.codeScan) >= time.Minute {
		manifest, err := code.Scan(ctx, e.DataDir(), state.Roots)
		if err != nil {
			return "Не удалось прочитать привязанные папки · " + err.Error()
		}
		control.code = manifest
		control.codeScan = time.Now()
		control.chunkAt = 0
	}
	manifest := control.code
	count := 0
	for _, repo := range manifest.Repositories {
		count += len(repo.Files)
	}
	head, err := exchange(fullProfileRequest{Op: "code.head"})
	if err != nil {
		return err.Error()
	}
	if head.CodeRevision == state.CodeRevision && manifest.Revision == state.CodeWorkRevision {
		return fullCodeSynced(code)
	}
	workRevision := manifest.Revision
	baseRevision := state.CodeRevision
	if state.CodeWorkRevision != "" && state.CodeWorkRevision != state.CodeRevision {
		// Working trees remain unchanged after a download. A later local edit
		// still descends from the last working-tree revision, not the download.
		baseRevision = state.CodeWorkRevision
	}
	if head.CodeRevision != "" && head.CodeRevision != manifest.Revision &&
		(manifest.Revision == state.CodeWorkRevision || len(state.Roots) == 0) {
		reply, err := exchange(fullProfileRequest{Op: "code.manifest", Revision: head.CodeRevision})
		if err != nil {
			return err.Error()
		}
		if reply.Code == nil || reply.Code.Revision != head.CodeRevision {
			return errFullProfileData.Error()
		}
		remaining, err := downloadFullProfileChunks(code, *reply.Code, exchange)
		if err != nil {
			return err.Error()
		}
		if remaining != 0 {
			return fmt.Sprintf("Восстанавливается копия кода · осталось блоков: %d", remaining)
		}
		manifest = *reply.Code
	} else if head.CodeRevision != manifest.Revision {
		hashes := manifest.ChunkHashes()
		// Cap the work for one pass. Confirmed chunks are skipped after
		// reconnects, and completed batches advance the in-memory cursor.
		if err := uploadFullProfileChunks(code, hashes, &control.chunkAt, exchange); err != nil {
			return err.Error()
		}
		if control.chunkAt < len(hashes) {
			return fmt.Sprintf("Передаётся код · блоков %d из %d · файлов в снимке %d", control.chunkAt, len(hashes), count)
		}
		reply, err := exchange(fullProfileRequest{Op: "code.commit", Base: baseRevision, Code: &manifest})
		if errors.Is(err, store.ErrFullProfileConflict) {
			return "Конфликт версий кода · обе версии сохранены"
		}
		if err != nil {
			return err.Error()
		}
		if reply.CodeRevision != manifest.Revision {
			return errFullProfileData.Error()
		}
	}
	// The local copy uses the same content-addressed storage. No operation
	// materializes a received file into the user's working tree.
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if !e.fullProfileCurrent(state) {
		return "Полная синхронизация остановлена"
	}
	current, err := code.Manifest()
	if err != nil {
		return err.Error()
	}
	if _, err := code.Commit(current.Revision, manifest); err != nil {
		return err.Error()
	}
	state.CodeRevision = manifest.Revision
	state.CodeWorkRevision = workRevision
	if err := e.saveFullProfile(state); err != nil {
		return errFullProfileData.Error()
	}
	return fullCodeSynced(code)
}

func fullCodeSynced(code *managedcode.Store) string {
	manifest, err := code.Manifest()
	if err != nil {
		return err.Error()
	}
	count := 0
	for _, repo := range manifest.Repositories {
		count += len(repo.Files)
	}
	return fmt.Sprintf("Данные синхронизированы · файлов кода: %d", count)
}

func downloadFullProfileChunks(code *managedcode.Store, manifest managedcode.Manifest, exchange fullProfileExchange) (int, error) {
	var missing []string
	for _, hash := range manifest.ChunkHashes() {
		if _, err := code.ReadChunk(hash); errors.Is(err, os.ErrNotExist) {
			missing = append(missing, hash)
		} else if err != nil {
			return len(missing), err
		}
	}
	limit := min(len(missing), 8)
	for i := 0; i < limit; i += 2 {
		batch := missing[i:min(i+2, limit)]
		reply, err := exchange(fullProfileRequest{Op: "code.download", Revision: manifest.Revision, Hashes: batch})
		if err != nil {
			return len(missing) - i, err
		}
		if len(reply.Chunks) != len(batch) {
			return len(missing) - i, errFullProfileData
		}
		for index, chunk := range reply.Chunks {
			if chunk.Hash != batch[index] {
				return len(missing) - i, errFullProfileData
			}
			if err := code.WriteChunk(chunk.Hash, chunk.Data); err != nil {
				return len(missing) - i, err
			}
		}
	}
	return len(missing) - limit, nil
}

func uploadFullProfileChunks(code *managedcode.Store, hashes []string, cursor *int, exchange fullProfileExchange) error {
	budget := 4 * fullCodeBatchBytes
	for processed := 0; *cursor < len(hashes) && budget > 0 && processed < 512; {
		end := min(*cursor+128, len(hashes))
		window := hashes[*cursor:end]
		reply, err := exchange(fullProfileRequest{Op: "code.missing", Hashes: window})
		if err != nil {
			return err
		}
		var batch []fullProfileChunk
		size := 0
		for _, hash := range reply.Missing {
			if !slices.Contains(window, hash) {
				return errFullProfileData
			}
			data, err := code.ReadChunk(hash)
			if err != nil {
				return err
			}
			if size+len(data) > fullCodeBatchBytes {
				if _, err := exchange(fullProfileRequest{Op: "code.chunks", Chunks: batch}); err != nil {
					return err
				}
				budget -= size
				batch = nil
				size = 0
				if budget <= 0 {
					return nil
				}
			}
			batch = append(batch, fullProfileChunk{Hash: hash, Data: data})
			size += len(data)
		}
		if len(batch) > 0 {
			if _, err := exchange(fullProfileRequest{Op: "code.chunks", Chunks: batch}); err != nil {
				return err
			}
			budget -= size
		}
		processed += len(window)
		*cursor = end
	}
	return nil
}

func (e *Engine) ReadFullProfileCode(root, name string) ([]byte, error) {
	if !e.store.IsSourceDesk() || e.protectedProfile() || e.NeedsBinding() {
		return nil, store.ErrFederation
	}
	state := e.fullProfileState()
	if state.Peer == "" || state.Binding == "" || !slices.Contains(state.Roots, root) {
		return nil, store.ErrFederation
	}
	bound, err := e.FullProfileRoots()
	if err != nil || !slices.Contains(bound, root) {
		return nil, store.ErrFederation
	}
	code, err := e.fullProfileCodeStore(state.Peer, state.Binding)
	if err != nil {
		return nil, err
	}
	return code.ReadLocal(root, name)
}
