package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/storage"
)

func profileTestCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func profileTestStore(t *testing.T, key string) *Store {
	t.Helper()
	st := testStore(t)
	box, err := secret.New(key)
	profileTestCheck(t, err)
	st.UseSecretBox(box)
	return st
}

func TestFullProfileIndependentCopies(t *testing.T) {
	left := profileTestStore(t, "local fixture key")
	right := profileTestStore(t, "server fixture key")
	profileTestCheck(t, left.EnsureAssistantChat())
	profileTestCheck(t, right.EnsureAssistantChat())
	_, err := left.db.Exec("UPDATE chats SET created_at='2026-12-30 12:00:00'")
	profileTestCheck(t, err)
	_, err = right.db.Exec("UPDATE chats SET created_at='2026-12-31 13:00:00'")
	profileTestCheck(t, err)
	for _, st := range []*Store{left, right} {
		profileTestCheck(t, st.SaveMemoryType("node", "сущность", "Сущность"))
		profileTestCheck(t, st.SaveMemoryType("edge", "относится", "относится к"))
	}
	profileTestCheck(t, left.AddMemoryRule("mask", "password=", "первичный набор"))
	profileTestCheck(t, right.AddMemoryRule("mask", "Bearer ", "первичный набор"))
	bootstrap, err := right.FullProfileSnapshot()
	profileTestCheck(t, err)
	for _, group := range []string{"chats", "memory"} {
		if _, exists := bootstrap.Groups[group]; exists {
			t.Fatalf("seed records should not make a user history conflict: %s", group)
		}
	}

	chats, err := left.Chats()
	profileTestCheck(t, err)
	profileTestCheck(t, left.AddChatMsg(chats[0].ID, "user", "локальная запись чата"))
	profileTestCheck(t, left.SetSetting("ui.poll_s", "12"))
	profileTestCheck(t, left.SetSetting("auth.origin", "локальная граница доступа"))
	profileTestCheck(t, right.SetSetting("auth.origin", "граница доступа сервера"))
	profileTestCheck(t, right.SetSetting("notify.snooze", "60"))
	profileTestCheck(t, left.SaveMemoryArea(&MemoryArea{Name: "notes", Title: "Личные заметки", Outbound: true}))
	_, err = left.SaveMemory(&Memory{Area: "notes", Kind: "fact", Text: "Память из рабочего профиля"})
	profileTestCheck(t, err)
	profileTestCheck(t, left.SaveSecret(&Secret{Name: "fixture-password", Kind: SecretPassword, CreatedBy: SecretByHuman}, "my test password"))
	profileTestCheck(t, left.SaveSecret(&Secret{Name: "device.key", Kind: SecretOther}, "machine secret"))
	profileTestCheck(t, left.SaveSecret(&Secret{Name: "device-ssh", Kind: SecretSSH, CreatedBy: SecretByHuman}, "machine ssh"))
	id, err := left.AddPersonalItem(PersonalItem{Title: "Личная карточка", Kind: "note"})
	profileTestCheck(t, err)
	profileTestCheck(t, left.SetSecretSetting(CalendarSettingsPrefix("fixtures@example.test")+"refresh_token", "calendar test token"))
	profileTestCheck(t, left.SaveMailDraft(MailDraft{ID: "draft-fixture", Account: "fixtures@example.test", Subject: "Черновик", Content: MailDraftContent{Text: "Копия"}}, ""))

	current, err := left.FullProfileSnapshot()
	profileTestCheck(t, err)
	encoded, err := json.Marshal(current)
	profileTestCheck(t, err)
	for _, forbidden := range []string{"auth.origin", "device.key", "machine secret", "device-ssh", "machine ssh"} {
		if bytes.Contains(encoded, []byte(forbidden)) {
			t.Fatalf("unexpected protected field: %s", forbidden)
		}
	}
	profileTestCheck(t, right.ApplyFullProfileSnapshot(nil, current))
	profileTestCheck(t, right.ApplyFullProfileSnapshot(nil, current))
	snapshot, err := right.FullProfileSnapshot()
	profileTestCheck(t, err)
	for name, revision := range current.Revisions() {
		if snapshot.Revisions()[name] != revision {
			t.Errorf("different revision after apply: %s", name)
		}
	}
	if v := right.Setting("auth.origin", ""); v != "граница доступа сервера" {
		t.Fatalf("local access settings changed: %q", v)
	}
	if masks, err := right.MemoryRules("mask"); err != nil || len(masks) != 1 || masks[0] != "Bearer " {
		t.Fatalf("local secret masking policy changed: %v", err)
	}
	if area, ok := right.MemoryArea("notes"); !ok || area.Outbound {
		t.Fatalf("memory area not imported or exported permission copied: %+v", area)
	}
	if got, _ := right.SecretValue("fixture-password"); got != "my test password" {
		t.Fatalf("secret is unreadable after resealing")
	}
	cipherLeft, _ := left.rawSecret("fixture-password")
	cipherRight, _ := right.rawSecret("fixture-password")
	if cipherLeft == cipherRight || !secret.Encrypted(cipherRight) {
		t.Fatal("secret was not encrypted with the destination key")
	}
	items, err := right.PersonalItems()
	profileTestCheck(t, err)
	if len(items) != 1 || items[0].ID != id {
		t.Fatal("private vault record was not copied")
	}
	var indexed int
	profileTestCheck(t, right.db.QueryRow("SELECT COUNT(*) FROM memories_fts WHERE memories_fts MATCH 'профиля'").Scan(&indexed))
	if indexed != 1 {
		t.Fatal("memory search index did not refresh")
	}
	if draft, err := right.MailDraft("draft-fixture"); err != nil || draft.Content.Text != "Копия" {
		t.Fatalf("draft not duplicated into the other copy: %v", err)
	}

	base := current.Revisions()
	profileTestCheck(t, right.SetSetting("ui.poll_s", "18"))
	profileTestCheck(t, left.SetSetting("ui.poll_s", "19"))
	offline, err := left.FullProfileSnapshot()
	profileTestCheck(t, err)
	if err := right.ApplyFullProfileSnapshot(base, offline.Delta(base)); !errors.Is(err, ErrFullProfileConflict) {
		t.Fatalf("expected concurrent edit conflict, got %v", err)
	}
	if left.Setting("ui.poll_s", "") != "19" || right.Setting("ui.poll_s", "") != "18" {
		t.Fatal("a conflicting version was overwritten")
	}
}

func TestFullProfileFilesUseContentAndStableMailIdentity(t *testing.T) {
	left := testStore(t)
	right := testStore(t)
	leftFiles := t.TempDir()
	rightFiles := t.TempDir()
	data := []byte("stored fixture")
	sha := storage.SHA256(data)
	back := storage.NewLocal("local", leftFiles)
	profileTestCheck(t, back.Put(storage.Key(sha), data))
	const insertMail = "INSERT INTO messages(id,message_id,account,uid,from_addr,date,status) VALUES(?, 'message-fixture', 'account-fixture', 0, 'from', '2026-12-30T00:00:00Z', 'inbox_ok')"
	_, err := left.db.Exec(insertMail, 42)
	profileTestCheck(t, err)
	att := &Attachment{MessageID: 42, Filename: "copy.txt", MIME: "text/plain", Size: int64(len(data)), Kind: AttKindDocument,
		Path: back.Path(storage.Key(sha)), SHA256: sha}
	profileTestCheck(t, left.InsertAttachment(att))

	manifest, err := left.FullProfileRevisions(leftFiles)
	profileTestCheck(t, err)
	group := "file/" + sha
	item, err := left.FullProfileGroup(group, leftFiles)
	profileTestCheck(t, err)
	if manifest[group] == "" || !reflect.DeepEqual(manifest, item.Revisions()) {
		t.Fatal("file manifest revision differs from bytes payload")
	}
	if err := right.ApplyFullProfileSnapshot(nil, item, rightFiles); err == nil {
		t.Fatal("attachment was accepted without its message")
	}
	_, err = right.db.Exec(insertMail, 98)
	profileTestCheck(t, err)
	profileTestCheck(t, right.ApplyFullProfileSnapshot(nil, item, rightFiles))
	profileTestCheck(t, right.ApplyFullProfileSnapshot(nil, item, rightFiles))
	files, err := right.AttachmentsOfMessage(98)
	profileTestCheck(t, err)
	if len(files) != 1 || files[0].MessageID != 98 {
		t.Fatal("attachment missing, duplicated or attached to the wrong letter")
	}
	got, err := os.ReadFile(files[0].Path)
	profileTestCheck(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("attachment bytes changed")
	}
	profileTestCheck(t, left.DeleteAttachment(att.ID))
	after, err := left.FullProfileSnapshot(leftFiles)
	profileTestCheck(t, err)
	profileTestCheck(t, right.ApplyFullProfileSnapshot(manifest, after.Delta(manifest), rightFiles))
	profileTestCheck(t, right.ApplyFullProfileSnapshot(manifest, after.Delta(manifest), rightFiles))
	if _, exists := right.FileBySHA(sha); exists {
		t.Fatal("confirmed removal did not reach other copy")
	}
}

func TestFullProfileDoesNotFollowFileOutsideRoot(t *testing.T) {
	st := testStore(t)
	files := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	data := []byte("outside")
	profileTestCheck(t, os.WriteFile(outside, data, 0600))
	sha := storage.SHA256(data)
	att := &Attachment{Filename: "file", Size: int64(len(data)), SHA256: sha, Path: outside}
	profileTestCheck(t, st.InsertAttachment(att))
	if _, err := st.FullProfileGroup("file/"+sha, files); err == nil {
		t.Fatal("file outside authorized root was read")
	}
}

func TestFullProfileProtectedCollisionRollsBack(t *testing.T) {
	left := profileTestStore(t, "left key")
	right := profileTestStore(t, "right key")
	const name = "fixture"
	profileTestCheck(t, left.SaveSecret(&Secret{Name: name, Kind: SecretPassword, CreatedBy: SecretByHuman}, "portable"))
	profileTestCheck(t, right.SaveSecret(&Secret{Name: name, Kind: SecretOther, CreatedBy: SecretByCore}, "system"))
	profileTestCheck(t, left.SetSetting("ui.poll_s", "12"))
	packet, err := left.FullProfileSnapshot()
	profileTestCheck(t, err)
	if err := right.ApplyFullProfileSnapshot(nil, packet); !errors.Is(err, ErrFullProfileConflict) {
		t.Fatalf("expected collision, got %v", err)
	}
	if value, _ := right.SecretValue(name); value != "system" {
		t.Fatal("overwrote a system secret")
	}
	if value := right.Setting("ui.poll_s", ""); value != "" {
		t.Fatal("transaction partially committed")
	}
}

func TestFullProfileCalendarCopiesSelectedEvent(t *testing.T) {
	left := testStore(t)
	right := testStore(t)
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	_, err := left.db.Exec(`INSERT INTO calendar_events(id,calendar,remote_id,revision,date_only,start_at,end_at,content)
		VALUES('selected','calendar','remote',1,0,?,?,'{"Title":"Встреча"}')`, now, now)
	profileTestCheck(t, err)
	item, err := left.FullProfileGroup("calendar/selected")
	profileTestCheck(t, err)
	profileTestCheck(t, right.ApplyFullProfileSnapshot(nil, item))
	event, err := right.CalendarEvent("selected")
	profileTestCheck(t, err)
	if event.Title != "Встреча" {
		t.Fatalf("calendar record changed: %q", event.Title)
	}
}

func TestFullProfileCleanupUsesProvenanceAndFinalRevision(t *testing.T) {
	left := testStore(t)
	right := testStore(t)
	profileTestCheck(t, left.SetSetting("ui.poll_s", "12"))
	profileTestCheck(t, right.SetSetting("notify.snooze", "60"))
	const group = "setting/ui.poll_s"
	packet, err := left.FullProfileGroup(group)
	profileTestCheck(t, err)
	profileTestCheck(t, right.ApplyOwnedFullProfileGroup("peer", "binding", group, "", packet.Groups[group], ""))
	profileTestCheck(t, right.ApplyOwnedFullProfileGroup("peer", "binding", group, "", packet.Groups[group], ""))

	profileTestCheck(t, right.SetSetting("ui.poll_s", "17"))
	if err := right.CleanupOwnedFullProfile("peer", "binding", packet.Revisions(), ""); !errors.Is(err, ErrFullProfileOwnership) {
		t.Fatalf("expected refusal after server edit without final copy, got %v", err)
	}
	final, err := right.FullProfileGroup(group)
	profileTestCheck(t, err)
	profileTestCheck(t, left.ApplyFullProfileSnapshot(packet.Revisions(), final))
	profileTestCheck(t, right.VerifyOwnedFullProfileCleanup("peer", "binding", final.Revisions(), ""))
	profileTestCheck(t, right.CleanupOwnedFullProfile("peer", "foreign", final.Revisions(), ""))
	if right.Setting("ui.poll_s", "") != "17" {
		t.Fatal("foreign binding removed a record")
	}
	profileTestCheck(t, right.CleanupOwnedFullProfile("peer", "binding", final.Revisions(), ""))
	profileTestCheck(t, right.CleanupOwnedFullProfile("peer", "binding", final.Revisions(), ""))
	if left.Setting("ui.poll_s", "") != "17" || right.Setting("ui.poll_s", "") != "" || right.Setting("notify.snooze", "") != "60" {
		t.Fatal("return did not preserve the working copy and independent server data")
	}
}

func TestFullProfileCleanupPersonalPreservesEarlierServerProject(t *testing.T) {
	ctx := context.Background()
	left := testStore(t)
	right := testStore(t)
	const peer = "personal-source"
	profileTestCheck(t, left.CreatePersonalProject("returned", "Проект Mac"))
	profileTestCheck(t, right.CreatePersonalProject("retained", "Проект сервера"))
	batch, err := left.ExportPersonalSync(ctx, "server")
	profileTestCheck(t, err)
	_, err = right.ApplyPersonalSync(ctx, peer, batch)
	profileTestCheck(t, err)
	profileTestCheck(t, right.CaptureOwnedPersonalProfile(peer, "binding"))
	_, err = right.db.Exec("UPDATE personal_projects SET goal=? WHERE id=?", "Уточнено на сервере", "returned")
	profileTestCheck(t, err)
	before, err := left.FullProfilePersonalProof()
	profileTestCheck(t, err)
	if err := right.CleanupOwnedFullProfile(peer, "binding", before, ""); !errors.Is(err, ErrFullProfileOwnership) {
		t.Fatalf("expected refusal without confirmed server edit, got %v", err)
	}
	batch, err = right.ExportPersonalSync(ctx, peer)
	profileTestCheck(t, err)
	_, err = left.ApplyPersonalSync(ctx, "server", batch)
	profileTestCheck(t, err)
	proof, err := left.FullProfilePersonalProof()
	profileTestCheck(t, err)
	profileTestCheck(t, right.CleanupOwnedFullProfile(peer, "binding", proof, ""))
	profileTestCheck(t, right.CleanupOwnedFullProfile(peer, "binding", proof, ""))
	var local, earlier int
	profileTestCheck(t, right.db.QueryRow("SELECT COUNT(*) FROM personal_projects WHERE id='returned'").Scan(&local))
	profileTestCheck(t, right.db.QueryRow("SELECT COUNT(*) FROM personal_projects WHERE id='retained'").Scan(&earlier))
	if local != 0 || earlier != 1 {
		t.Fatal("cleanup failed to isolate project ownership")
	}
	var goal string
	profileTestCheck(t, left.db.QueryRow("SELECT goal FROM personal_projects WHERE id='returned'").Scan(&goal))
	if goal != "Уточнено на сервере" {
		t.Fatal("server edit was not preserved on the source")
	}
}
