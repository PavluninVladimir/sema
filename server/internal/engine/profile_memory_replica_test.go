package engine

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestFolderMemoryCopiesPublishedHistoryFindings(t *testing.T) {
	e, st := newTestEngine(t, "unused", &fakeProvider{})
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const folder, area = "/repo/history", "project-shared"
	settings := &store.MemoryArea{Name: area, Title: area, Confirm: "auto"}
	check(st.SaveMemoryArea(settings))
	station := &store.Agent{Name: "station", Fingerprint: "fixture", State: store.AgentOK, Allowed: []string{CanMemory}}
	check(st.SaveAgent(station))
	publish := func(path, suffix string) store.MemoryHistorySession {
		t.Helper()
		client, err := st.MemoryConsumer(store.ConsumerMCP, "Codex", path)
		check(err)
		check(st.SetConsumerAreas(client.ID, []string{area}))
		session := store.MemoryHistorySession{
			MemoryHistoryScope: store.MemoryHistoryScope{Device: station.Name, Fingerprint: station.Fingerprint,
				Agent: client.Name, Consumer: client.ID, Path: path, Area: area},
			ExternalID: suffix, Updated: time.Now().UTC().Format(time.RFC3339),
		}
		_, err = st.AddMemoryHistory(ctx, session, []store.MemoryHistoryMessage{
			{ID: suffix, Role: "user", Text: "raw session text " + suffix, At: session.Updated},
		})
		check(err)
		sessions, err := st.MemoryHistorySessions(ctx, 10)
		check(err)
		for _, candidate := range sessions {
			if candidate.Path == path {
				session, err = st.MemoryHistorySession(ctx, candidate.ID)
				check(err)
				break
			}
		}
		messages, err := st.MemoryHistorySearch(ctx, session, "raw", 0, 10)
		check(err)
		if len(messages) != 1 {
			t.Fatalf("want one source message, got %d", len(messages))
		}
		sources := []int64{messages[0].Number}
		_, err = st.AddMemoryHistoryCandidates(ctx, session, []store.MemoryHistoryCandidate{
			{Kind: store.MemFact, Text: "fact " + suffix, Sources: sources},
			{Kind: store.MemLesson, Text: "lesson " + suffix, Sources: sources},
			{Kind: store.MemCrystal, Text: "crystal " + suffix, Sources: sources},
			{Kind: store.MemFact, Text: "unapproved " + suffix, Sources: sources},
		}, 0, 0)
		check(err)
		proposals, err := st.MemoryHistoryCandidates(ctx, session)
		check(err)
		for _, proposal := range proposals {
			if proposal.Text != "unapproved "+suffix {
				check(st.SetMemoryHistoryCandidate(ctx, session, proposal, true))
			}
		}
		return session
	}
	session := publish(folder, "selected")
	publish("/repo/other", "other")
	scope := store.FolderMemoryCopyArea(fmt.Sprintf("%x", sha256.Sum256([]byte(folder))), area)
	assertCopy := func(want ...string) {
		t.Helper()
		items, err := e.Federation().FolderMemoryCopyItems(ctx, scope)
		check(err)
		texts := make([]string, 0, len(items))
		for _, item := range items {
			texts = append(texts, item.Text)
		}
		slices.Sort(texts)
		if !slices.Equal(texts, want) {
			t.Fatalf("copied %v, want %v", texts, want)
		}
	}
	assertCopy("fact selected", "lesson selected")
	settings.Confirm = "ask"
	check(st.SaveMemoryArea(settings))
	assertCopy()
	check(st.RequestMemoryHistory(ctx, session.MemoryHistoryScope))
	pending, err := st.MemoryHistoryPending(ctx)
	check(err)
	if len(pending) != 1 {
		t.Fatalf("want a single history permission request, got %d", len(pending))
	}
	check(st.ApproveMemoryHistory(ctx, pending[0].ID))
	assertCopy("fact selected", "lesson selected")
	station.Allowed = nil
	check(st.SaveAgent(station))
	assertCopy()
	station.Allowed = []string{CanMemory}
	check(st.SaveAgent(station))
	check(st.DeleteMemoryHistory(ctx, session.ID))
	assertCopy()
}

func TestFolderMemoryCopiesRequireBothGrantsAndStopOnRemoval(t *testing.T) {
	source, destination, origin, receiver := pairedControlEngines(t)
	destination.store.SetSourceDesk(true)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const folder, area = "/repo/work", "project-shared"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(folder)))
	scope := store.FolderMemoryCopyArea(digest, area)
	check(source.store.SaveMemoryArea(&store.MemoryArea{Name: area, Title: area}))
	remember := func(path, name, kind, text string, confirmed bool) {
		t.Helper()
		consumer, err := source.store.MemoryConsumer(store.ConsumerMCP, name, path)
		check(err)
		check(source.store.SetConsumerAreas(consumer.ID, []string{area}))
		session, err := source.store.StartMemorySession(consumer.ID, name, "")
		check(err)
		_, err = source.store.SaveMemory(&store.Memory{
			Area: area, Kind: kind, Text: text, Confirmed: confirmed, SessionID: session,
		})
		check(err)
	}
	remember(folder, "Codex", store.MemFact, "confirmed folder fact", true)
	remember(folder, "pi", store.MemLesson, "confirmed folder lesson", true)
	remember("/repo/unrelated", "Codex", store.MemFact, "different folder", true)
	remember(folder, "Other", store.MemLesson, "different client", true)
	remember(folder, "Codex", store.MemFact, "unconfirmed record", false)
	remember(folder, "Codex", store.MemCrystal, "session summary", true)
	want := []store.ProfileMemoryCopyItem{{Text: "confirmed folder lesson"}, {Text: "confirmed folder fact"}}
	items, err := source.Federation().FolderMemoryCopyItems(ctx, scope)
	check(err)
	if !slices.Equal(items, want) {
		t.Fatalf("copied records = %#v", items)
	}

	local, agent := net.Pipe()
	t.Cleanup(func() { _ = local.Close(); _ = agent.Close() })
	link := &link{conn: local, out: bufio.NewWriter(local), waiting: make(map[int]chan json.RawMessage)}
	source.links["relay"] = link
	var selected atomic.Bool
	go func() {
		reader := bufio.NewReader(agent)
		for {
			wire, err := readFramed(reader)
			if err != nil {
				return
			}
			var request struct {
				ID     int
				Method string
				Params map[string]any
			}
			if json.Unmarshal(wire, &request) != nil || request.Method != "обмен.память_папок" ||
				request.Params == nil || len(request.Params) != 0 {
				return
			}
			peers := []string{}
			if selected.Load() {
				peers = append(peers, receiver.Address)
			}
			raw, _ := json.Marshal(map[string]any{"folders": []selectedFolderMemory{
				{PathDigest: digest, Peers: peers, Restricted: true},
				{PathDigest: fmt.Sprintf("%x", sha256.Sum256([]byte("/another"))), Peers: []string{}, Restricted: true},
			}})
			link.waitMu.Lock()
			if pending := link.waiting[request.ID]; pending != nil {
				pending <- raw
			}
			link.waitMu.Unlock()
		}
	}()
	if source.SetProfileMemorySend(receiver.ID, scope, true) == nil {
		t.Fatal("send grant accepted without an explicit selection")
	}
	selected.Store(true)
	check(source.SetProfileMemorySend(receiver.ID, scope, true))
	source.syncProfileMemoryCopies(ctx)
	scopes, err := destination.Federation().ProfileMemoryReceiveScopes(ctx, origin.ID)
	check(err)
	if len(scopes) != 0 {
		t.Fatal("sender created a receive grant")
	}
	check(destination.SetProfileMemoryReceive(origin.ID, scope, true))
	source.syncProfileMemoryCopies(ctx)
	scopes, err = destination.Federation().ProfileMemoryReceiveScopes(ctx, origin.ID)
	check(err)
	if scopes[scope].Digest != store.ProfileMemoryCopyDigest(want) || destination.Federation().ProfileAccessGranted(origin.ID) {
		t.Fatal("copy missing or broader access granted")
	}

	selected.Store(false)
	source.syncProfileMemoryCopies(ctx)
	source.syncProfileMemoryCopies(ctx)
	scopes, err = destination.Federation().ProfileMemoryReceiveScopes(ctx, origin.ID)
	check(err)
	if scopes[scope].Digest != store.ProfileMemoryCopyDigest(nil) {
		t.Fatal("removing the folder destination did not remove the copy")
	}
	check(destination.SetProfileMemoryReceive(origin.ID, scope, false))
	scopes, err = destination.Federation().ProfileMemoryReceiveScopes(ctx, origin.ID)
	check(err)
	if len(scopes) != 0 {
		t.Fatal("revoking receive left a copy grant")
	}
}

func TestProfileMemoryCopyGrantsAndReconnect(t *testing.T) {
	desk, host, desktop, server := pairedControlEngines(t)
	desk.store.SetSourceDesk(true)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const sema = "project-sema"
	const threadfin = "project-threadfin"
	const empty = "project-empty"
	for _, area := range []string{sema, threadfin, empty, "personal"} {
		check(desk.store.SaveMemoryArea(&store.MemoryArea{Name: area, Title: area}))
	}
	check(desk.store.AddMemoryRule("mask", "profile-memory-secret=", "test"))
	save := func(record store.Memory) {
		t.Helper()
		_, err := desk.store.SaveMemory(&record)
		check(err)
	}
	for _, record := range []store.Memory{
		{Area: sema, Kind: store.MemFact, Text: "local project fact", Confirmed: true},
		{Area: sema, Kind: store.MemFact, Text: "unconfirmed record"},
		{Area: sema, Kind: store.MemCrystal, Text: "session text", Confirmed: true},
		{Area: sema, Kind: store.MemLesson, Text: "profile-memory-secret=classified", Confirmed: true},
		{Area: threadfin, Kind: store.MemLesson, Text: "threadfin local lesson", Confirmed: true},
		{Area: "personal", Kind: store.MemFact, Text: "personal record", Confirmed: true},
	} {
		save(record)
	}
	if host.SetProfileMemoryReceive(desktop.ID, sema, true) == nil {
		t.Fatal("paired devices granted memory access automatically")
	}
	check(host.AllowProfile(desktop.ID, true))
	check(desk.SelectProfile(ctx, server.ID))
	if host.SetProfileMemoryReceive(desktop.ID, "personal", true) == nil ||
		desk.SetProfileMemorySend(server.ID, "personal", true) == nil {
		t.Fatal("non-code area was allowed")
	}
	f := host.Federation()
	read := func(area string, expect ...string) {
		t.Helper()
		view, err := f.ReadProfileCodeMemory(ctx, desktop.ID, area, "")
		check(err)
		if !view.Replica || !slices.Equal(view.Items, expect) {
			t.Fatalf("area %s has %+v, want replica with %v", area, view, expect)
		}
	}
	denied := func(area string) {
		t.Helper()
		view, err := f.ReadProfileCodeMemory(ctx, desktop.ID, area, "")
		if err == nil && (!view.NoAreas || len(view.Items) != 0 || view.Replica) {
			t.Fatalf("area %s is visible without a server grant", area)
		}
	}

	check(desk.SetProfileMemorySend(server.ID, sema, true))
	check(host.SetProfileMemoryReceive(desktop.ID, threadfin, true))
	desk.syncProfileMemoryCopies(ctx)
	denied(sema)
	read(threadfin)
	check(host.SetProfileMemoryReceive(desktop.ID, sema, true))
	check(desk.SetProfileMemorySend(server.ID, threadfin, true))
	check(host.SetProfileMemoryReceive(desktop.ID, empty, true))
	check(desk.SetProfileMemorySend(server.ID, empty, true))
	desk.Federation().Online = func(string) bool { return false }
	desk.syncProfileMemoryCopies(ctx)
	read(sema)
	desk.Federation().Online = func(string) bool { return true }
	desk.syncProfileMemoryCopies(ctx)
	read(sema, "local project fact")
	read(threadfin, "threadfin local lesson")
	read(empty)
	denied("personal")
	if _, ok := host.store.MemoryArea(sema); ok || f.FullProfileGrant(desktop.ID) != "" {
		t.Fatal("copy granted access to ordinary memory or full profile")
	}

	before, err := desk.Federation().ProfileMemorySendAreas(ctx)
	check(err)
	desk.syncProfileMemoryCopies(ctx)
	after, err := desk.Federation().ProfileMemorySendAreas(ctx)
	check(err)
	if !slices.Equal(before, after) {
		t.Fatal("unchanged records created another snapshot")
	}
	save(store.Memory{Area: sema, Kind: store.MemLesson, Text: "new local lesson", Confirmed: true})
	desk.syncProfileMemoryCopies(ctx)
	read(sema, "new local lesson", "local project fact")
	scopes, err := f.ProfileMemoryReceiveScopes(ctx, desktop.ID)
	check(err)

	desk.Federation().Online = func(string) bool { return false }
	check(desk.SetProfileMemorySend(server.ID, sema, false))
	desk.syncProfileMemoryCopies(ctx)
	read(sema, "new local lesson", "local project fact")
	desk.Federation().Online = func(string) bool { return true }
	desk.syncProfileMemoryCopies(ctx)
	read(sema)
	read(threadfin, "threadfin local lesson")

	old := profileMemoryCopyRequest{Area: sema, Revision: scopes[sema].Revision, Sequence: 1,
		Items: []store.ProfileMemoryCopyItem{{Text: "old project copy"}}}
	replay := func() {
		t.Helper()
		raw, err := json.Marshal(old)
		check(err)
		if _, err = desk.Federation().ModelRequest(ctx, server.ID, store.ProfileMemoryCopyOperation, raw); err == nil {
			t.Fatal("stale snapshot restored revoked data")
		}
	}
	replay()
	check(host.SetProfileMemoryReceive(desktop.ID, sema, false))
	denied(sema)
	check(host.SetProfileMemoryReceive(desktop.ID, sema, true))
	old.Sequence = 9999
	replay()
	read(sema)

	desk.Federation().Online = func(string) bool { return false }
	check(desk.SelectProfile(ctx, ""))
	if desk.SelectedProfilePeer() != "" {
		t.Fatal("returned profile still has the remote peer selected")
	}
	desk.syncProfileMemoryCopies(ctx)
	read(threadfin, "threadfin local lesson")
	desk.Federation().Online = func(string) bool { return true }
	desk.syncProfileMemoryCopies(ctx)
	read(threadfin)
	check(desk.SelectProfile(ctx, server.ID))
	desk.syncProfileMemoryCopies(ctx)
	read(threadfin)
	check(desk.SetProfileMemorySend(server.ID, threadfin, true))
	desk.syncProfileMemoryCopies(ctx)
	read(threadfin, "threadfin local lesson")
	// Selecting a different peer updates the same persisted setting used by SelectProfile.
	check(desk.store.SetSetting(profileBackendPeer, "next-peer"))
	desk.syncProfileMemoryCopies(ctx)
	read(threadfin)

	check(host.AllowProfile(desktop.ID, false))
	check(host.AllowProfile(desktop.ID, true))
	denied(sema)
	denied(threadfin)
}
