package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

type profileMemoryCopyRequest struct {
	Area, Revision string
	Sequence       int64
	Items          []store.ProfileMemoryCopyItem
}

type selectedFolderMemory struct {
	PathDigest string   `json:"path_digest"`
	Peers      []string `json:"peers"`
	Restricted bool     `json:"restricted"`
}

func (e *Engine) selectedFolderMemory(ctx context.Context, agent string) ([]selectedFolderMemory, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, err := e.AskAgent(ctx, agent, "обмен", "обмен.память_папок", struct{}{})
	var reply struct {
		Folders []selectedFolderMemory `json:"folders"`
	}
	if err != nil || len(raw) > 262144 || store.Strict(raw, &reply, 6) != nil || reply.Folders == nil {
		return nil, store.ErrFederation
	}
	for _, folder := range reply.Folders {
		if !folder.Restricted || !store.ValidMemoryFolderDigest(folder.PathDigest) {
			return nil, store.ErrFederation
		}
		for _, address := range folder.Peers {
			if !store.ValidMemoryFolderDigest(address) {
				return nil, store.ErrFederation
			}
		}
	}
	return reply.Folders, nil
}

type FolderMemoryCopyOption struct {
	Scope, Name string
}

type folderMemorySnapshot struct {
	folders []selectedFolderMemory
	err     error
}

func (e *Engine) folderMemorySelections(ctx context.Context, peers []store.FedPeer) map[string]folderMemorySnapshot {
	agents := make(map[string]bool)
	for _, peer := range peers {
		if e.folderMemoryPolicy(peer.ID) {
			agents[peer.Agent] = true
		}
	}
	type result struct {
		agent string
		folderMemorySnapshot
	}
	results := make(chan result, len(agents))
	for agent := range agents {
		go func() {
			folders, err := e.selectedFolderMemory(ctx, agent)
			results <- result{agent, folderMemorySnapshot{folders, err}}
		}()
	}
	snapshots := make(map[string]folderMemorySnapshot, len(agents))
	for range agents {
		snapshot := <-results
		snapshots[snapshot.agent] = snapshot.folderMemorySnapshot
	}
	return snapshots
}

// FolderMemoryCopyOptions lists scopes implied by the latest explicit layout
// and by current client access. An owner's send grant is still required.
func (e *Engine) FolderMemoryCopyOptions(ctx context.Context, peers []store.FedPeer) (map[string][]FolderMemoryCopyOption, error) {
	areas, err := e.store.MemoryAreas()
	if err != nil {
		return nil, err
	}
	clients, err := e.store.MemoryConsumers()
	if err != nil {
		return nil, err
	}
	names := make(map[string]string)
	allowed := make(map[string]map[string]bool)
	for _, client := range clients {
		if client.Kind == store.ConsumerMCP && (client.Name == "Codex" || client.Name == "pi") && filepath.IsAbs(client.Path) {
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(client.Path)))
			names[digest] = filepath.Base(client.Path)
			if allowed[digest] == nil {
				allowed[digest] = make(map[string]bool)
			}
			for _, area := range client.Areas {
				allowed[digest][area] = true
			}
		}
	}
	snapshots := e.folderMemorySelections(ctx, peers)
	options := make(map[string][]FolderMemoryCopyOption)
	for _, peer := range peers {
		if !e.folderMemoryPolicy(peer.ID) {
			continue
		}
		for _, folder := range snapshots[peer.Agent].folders {
			if !slices.Contains(folder.Peers, peer.Address) {
				continue
			}
			for _, area := range areas {
				scope := store.FolderMemoryCopyArea(folder.PathDigest, area.Name)
				if area.Forget || scope == "" || !allowed[folder.PathDigest][area.Name] {
					continue
				}
				option := FolderMemoryCopyOption{Scope: scope, Name: names[folder.PathDigest]}
				if !slices.Contains(options[peer.ID], option) {
					options[peer.ID] = append(options[peer.ID], option)
				}
			}
		}
	}
	return options, nil
}

func (e *Engine) folderMemoryPolicy(peer string) bool {
	return e.store != nil && !e.NeedsBinding() && !e.protectedProfile() && e.Federation().ProfileBinding(peer) != ""
}

func (e *Engine) folderMemoryPeer(peer string) (store.FedPeer, error) {
	peers, err := e.Federation().Peers()
	if err == nil {
		for _, candidate := range peers {
			if candidate.ID == peer && candidate.Active() {
				return candidate, nil
			}
		}
	}
	return store.FedPeer{}, store.ErrFederation
}

func (e *Engine) folderMemoryScopeSelected(ctx context.Context, peer, scope string) (bool, error) {
	if !e.folderMemoryPolicy(peer) {
		return false, store.ErrFederation
	}
	p, err := e.folderMemoryPeer(peer)
	if err != nil {
		return false, err
	}
	folders, err := e.selectedFolderMemory(ctx, p.Agent)
	if err != nil {
		return false, err
	}
	return e.folderMemoryScopeIn(folders, p.Address, scope)
}

func (e *Engine) folderMemoryScopeIn(folders []selectedFolderMemory, address, scope string) (bool, error) {
	digest, area, ok := store.ParseFolderMemoryCopyArea(scope)
	if !ok {
		return false, store.ErrFederation
	}
	for _, folder := range folders {
		if folder.PathDigest == digest && slices.Contains(folder.Peers, address) {
			clients, err := e.store.FolderMemoryConsumers(digest, area)
			return len(clients) != 0, err
		}
	}
	return false, nil
}

func (e *Engine) SetProfileMemoryReceive(peer, area string, allow bool) error {
	e.fullProfile.applyMu.Lock()
	defer e.fullProfile.applyMu.Unlock()
	_, _, folder := store.ParseFolderMemoryCopyArea(area)
	if e.store == nil || folder && allow && !e.folderMemoryPolicy(peer) ||
		!folder && (e.store.IsSourceDesk() || allow && !e.ProfileAccessAllowed(peer)) {
		return store.ErrFederation
	}
	if err := e.Federation().SetProfileMemoryReceive(peer, area, allow); err != nil {
		return err
	}
	if !allow && !folder {
		e.profileStream.discard(peer)
	}
	return nil
}

func (e *Engine) SetProfileMemorySend(peer, area string, allow bool) error {
	if _, _, folder := store.ParseFolderMemoryCopyArea(area); folder {
		e.profileBackend.memorySendMu.Lock()
		defer e.profileBackend.memorySendMu.Unlock()
		if allow {
			selected, err := e.folderMemoryScopeSelected(context.Background(), peer, area)
			if err != nil || !selected {
				return store.ErrFederation
			}
		}
		return e.Federation().SetProfileMemorySend(peer, area, allow)
	}
	e.profileBackend.mu.Lock()
	defer e.profileBackend.mu.Unlock()
	if e.store == nil || !e.store.IsSourceDesk() ||
		allow && (peer == "" || peer != e.SelectedProfilePeer() || e.NeedsBinding() || e.protectedProfile() || e.fullProfileState().Grant != "") {
		return store.ErrFederation
	}
	return e.Federation().SetProfileMemorySend(peer, area, allow)
}

func (e *Engine) receiveProfileMemoryCopy(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	e.fullProfile.applyMu.Lock()
	defer e.fullProfile.applyMu.Unlock()
	legacy := e.ProfileAccessAllowed(peer)
	folder := e.folderMemoryPolicy(peer)
	if !legacy && !folder {
		return nil, store.ErrFederation
	}
	f := e.Federation()
	if len(raw) == 0 {
		scopes, err := f.ProfileMemoryReceiveScopes(ctx, peer)
		if err != nil {
			return nil, err
		}
		for scope := range scopes {
			_, _, restricted := store.ParseFolderMemoryCopyArea(scope)
			if restricted && !folder || !restricted && !legacy {
				delete(scopes, scope)
			}
		}
		return json.Marshal(scopes)
	}
	var req profileMemoryCopyRequest
	if err := store.Strict(raw, &req, 6); err != nil {
		return nil, store.ErrFederation
	}
	_, _, restricted := store.ParseFolderMemoryCopyArea(req.Area)
	if restricted && !folder || !restricted && !legacy {
		return nil, store.ErrFederation
	}
	return nil, f.SaveProfileMemoryCopy(ctx, peer, req.Area, req.Revision, req.Sequence, req.Items)
}

func (e *Engine) runProfileMemoryCopies(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		e.syncProfileMemoryCopies(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (e *Engine) syncProfileMemoryCopies(ctx context.Context) {
	if e.NeedsBinding() || e.protectedProfile() {
		return
	}
	f := e.Federation()
	areas, err := f.ProfileMemorySendAreas(ctx)
	if err != nil {
		return
	}
	selected := e.SelectedProfilePeer()
	folderPeers := make(map[string]store.FedPeer)
	wanted := make(map[string]bool)
	for _, area := range areas {
		if _, _, folder := store.ParseFolderMemoryCopyArea(area.Area); folder && area.Enabled {
			wanted[area.Peer] = true
		}
	}
	var snapshots map[string]folderMemorySnapshot
	if len(wanted) != 0 {
		peers, err := f.Peers()
		if err != nil {
			return
		}
		peers = slices.DeleteFunc(peers, func(peer store.FedPeer) bool { return !wanted[peer.ID] || !e.folderMemoryPolicy(peer.ID) })
		for _, peer := range peers {
			folderPeers[peer.ID] = peer
		}
		snapshots = e.folderMemorySelections(ctx, peers)
	}
	scopes := make(map[string]map[string]store.ProfileMemoryReceiveScope)
	for _, area := range areas {
		if ctx.Err() != nil {
			return
		}
		_, _, folder := store.ParseFolderMemoryCopyArea(area.Area)
		if !folder && (!e.store.IsSourceDesk() || area.Enabled && (area.Peer != selected || e.fullProfileState().Grant != "")) {
			continue
		}
		if folder && area.Enabled {
			p, ok := folderPeers[area.Peer]
			snapshot, found := snapshots[p.Agent]
			if !ok || !found || snapshot.err != nil {
				continue
			}
			allowed, err := e.folderMemoryScopeIn(snapshot.folders, p.Address, area.Area)
			if err != nil {
				continue
			}
			if !allowed {
				_ = e.SetProfileMemorySend(area.Peer, area.Area, false)
				continue
			}
		}
		if binding := f.ProfileBinding(area.Peer); binding == "" || binding != area.Binding || !f.ProfilePeerOnline(area.Peer) {
			continue
		}
		if _, probed := scopes[area.Peer]; !probed {
			var scopesForPeer map[string]store.ProfileMemoryReceiveScope
			reply, err := f.ModelRequest(ctx, area.Peer, store.ProfileMemoryCopyOperation, nil)
			if err != nil || store.Strict(reply, &scopesForPeer, 4) != nil {
				scopes[area.Peer] = nil
			} else {
				scopes[area.Peer] = scopesForPeer
			}
		}
		grants := scopes[area.Peer]
		if grants == nil {
			continue
		}
		e.syncProfileMemoryArea(ctx, area, grants[area.Area])
	}
}

func (e *Engine) syncProfileMemoryArea(ctx context.Context, area store.ProfileMemorySendArea, scope store.ProfileMemoryReceiveScope) {
	f := e.Federation()
	if scope.Revision == "" {
		if !area.Enabled {
			_ = f.AckProfileMemoryRevoke(ctx, area)
		}
		return
	}
	req := profileMemoryCopyRequest{Area: area.Area, Revision: scope.Revision, Sequence: area.Sequence + 1}
	_, _, folder := store.ParseFolderMemoryCopyArea(area.Area)
	if area.Enabled {
		var items []store.ProfileMemoryCopyItem
		var err error
		if folder {
			items, err = f.FolderMemoryCopyItems(ctx, area.Area)
		} else {
			items, err = f.ProfileMemoryCopyItems(ctx, area.Area)
		}
		if err != nil {
			return
		}
		req.Items = items
	}
	// The RPC carries an encoded payload inside the standard federation envelope.
	// Keep the newest records that fit into one atomic replacement.
	limit := f.Limit("bytes") / 2
	raw, err := json.Marshal(req)
	for err == nil && len(raw) > limit && len(req.Items) > 0 {
		req.Items = req.Items[:len(req.Items)-1]
		raw, err = json.Marshal(req)
	}
	if err != nil || len(raw) > limit {
		return
	}
	if area.Enabled && store.ProfileMemoryCopyDigest(req.Items) == scope.Digest {
		return
	}
	if folder {
		e.profileBackend.memorySendMu.Lock()
		defer e.profileBackend.memorySendMu.Unlock()
	}
	if e.NeedsBinding() || e.protectedProfile() || f.ProfileBinding(area.Peer) != area.Binding ||
		area.Enabled && !folder && (area.Peer != e.SelectedProfilePeer() || e.fullProfileState().Grant != "") {
		return
	}
	if area.Enabled && folder {
		if selected, err := e.folderMemoryScopeSelected(ctx, area.Peer, area.Area); err != nil || !selected {
			return
		}
	}
	sequence, err := f.NextProfileMemorySend(ctx, area)
	if err != nil || sequence != req.Sequence {
		return
	}
	if _, err := f.ModelRequest(ctx, area.Peer, store.ProfileMemoryCopyOperation, raw); err != nil {
		return
	}
	if !area.Enabled {
		area.Sequence = sequence
		_ = f.AckProfileMemoryRevoke(ctx, area)
	}
}
