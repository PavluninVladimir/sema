package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/config"
	"github.com/PavluninVladimir/sema/server/internal/storage"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestFullProfilePortableModelKeepsLocalTrustAndKeys(t *testing.T) {
	left, _ := newTestEngine(t, "", nil)
	right, _ := newTestEngine(t, "", nil)
	cloud := ModelConf{Name: "full-profile-cloud", Type: "openai", BaseURL: "https://api.openai.com/v1",
		Model: "gpt-4.1", APIKey: "profile-test-portable-key", Trusted: true}
	if err := left.AddModel(cloud); err != nil {
		t.Fatal(err)
	}
	private := ModelConf{Name: "full-profile-local", Type: "openai", BaseURL: "http://127.0.0.1:8080/v1",
		Model: "local", APIKey: "profile-test-machine-key"}
	if err := left.AddModel(private); err != nil {
		t.Fatal(err)
	}
	name := "model/" + cloud.Name
	models, err := left.fullProfileModelSnapshot("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := models.Groups["model/"+private.Name]; ok {
		t.Fatal("local model was exported")
	}
	data := models.Groups[name]
	if len(data) == 0 || bytes.Contains(data, []byte("trusted")) || !bytes.Contains(data, []byte(cloud.APIKey)) {
		t.Fatal("transfer omitted portable data or included local trust")
	}
	if err := right.applyFullProfileGroup(name, "", data); err != nil {
		t.Fatal(err)
	}
	if err := right.applyFullProfileGroup(name, "", data); err != nil {
		t.Fatalf("replayed model transfer: %v", err)
	}
	actual, ok := right.modelConfOf(cloud.Name)
	if !ok || actual.Trusted || actual.APIKey != cloud.APIKey {
		t.Fatal("portable model did not reappear with default trust")
	}

	conflicting, _ := newTestEngine(t, "", nil)
	cloud.APIKey = "profile-test-existing-key"
	if err := conflicting.AddModel(cloud); err != nil {
		t.Fatal(err)
	}
	if err := conflicting.applyFullProfileGroup(name, "", data); !errors.Is(err, store.ErrFullProfileConflict) {
		t.Fatalf("expected conflict over existing credentials: %v", err)
	}
	actual, _ = conflicting.modelConfOf(cloud.Name)
	if !actual.Trusted || actual.APIKey != cloud.APIKey {
		t.Fatal("existing model credentials or local trust changed")
	}
}

func TestFullProfileInitialEngineRowsAreCompatible(t *testing.T) {
	left, leftStore := newTestEngine(t, "", nil)
	right, rightStore := newTestEngine(t, "", nil)
	left.ensureMemorySeed()
	right.ensureMemorySeed()
	if err := leftStore.EnsureAssistantChat(); err != nil {
		t.Fatal(err)
	}
	if err := rightStore.EnsureAssistantChat(); err != nil {
		t.Fatal(err)
	}
	a, err := left.fullProfileRevisions()
	if err != nil {
		t.Fatal(err)
	}
	b, err := right.fullProfileRevisions()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"chats", "memory", "memory-types"} {
		if a[name] != b[name] || (name == "memory-types" && a[name] == "") {
			t.Fatalf("different startup revision for %s", name)
		}
	}
}

func TestFullProfileReturnGmailAdoptionAndLastCopy(t *testing.T) {
	ctx := context.Background()
	desk, host, desktop, server := pairedControlEngines(t)
	desk.store.SetSourceDesk(true)
	const account = "return@gmail.example"
	const deskAlias = "Gmail на Mac"
	desk.conf.Mail = config.Mail{Name: deskAlias, Username: account, Auth: "password", IMAPHost: "imap.gmail.com", IMAPPort: 993, Password: "app-password"}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := desk.TransferGmail(ctx, server.ID, deskAlias, account); !errors.Is(err, ErrGmailPending) {
		t.Fatalf("expected confirmation request, got %v", err)
	}
	check(host.DecideGmail(host.GmailOffers()[0].ID, true))
	host.mailControl.verify = func(ctx context.Context, conf store.MailConf) (store.MailConf, error) {
		return verifyTransferredGmail(ctx, conf, func(_ config.Mail, guard func() error) error { return guard() })
	}
	check(desk.TransferGmail(ctx, server.ID, deskAlias, account))
	check(host.AllowProfile(desktop.ID, true))
	check(host.adoptFullProfileMail(desktop.ID, []string{account}))
	ids, err := desk.fullProfileMailReturnIdentities(server.ID)
	check(err)
	if len(ids) != 1 || desk.RequireMailSource(deskAlias) == nil {
		t.Fatal("mail should stay assigned to the server")
	}
	msg := &store.Message{MessageID: "<fixture-mail>", Account: account, FromAddr: "hello@example.org", Date: time.Now().UTC(),
		Subject: "last message", Status: store.StatusInboxOK}
	check(host.store.InsertMessage(msg))
	check(host.store.SaveBody(msg.ID, store.Body{Text: "last body"}))
	data := []byte("last attachment")
	sha := storage.SHA256(data)
	back := storage.NewLocal("local", host.FilesDir())
	check(back.Put(storage.Key(sha), data))
	serverFile := &store.Attachment{MessageID: msg.ID, Filename: "last.txt", MIME: "text/plain", Size: int64(len(data)),
		Kind: store.AttKindDocument, SHA256: sha, Path: back.Path(storage.Key(sha))}
	check(host.store.InsertAttachment(serverFile))
	check(host.pauseFullProfileMail(desktop.ID, ids))
	// The first response may have been lost. The same request persists the
	// same pause and the Desk still does not start Gmail before completing it.
	check(host.pauseFullProfileMail(desktop.ID, ids))
	if host.RequireMailSource(account) == nil || desk.RequireMailSource(deskAlias) == nil {
		t.Fatal("returned mail can be loaded on one side before the last copy")
	}
	binding := host.Federation().ProfileBinding(desktop.ID)
	if err := host.verifyFullProfileOwnedCleanup(desktop.ID, binding, nil); !errors.Is(err, store.ErrFullProfileOwnership) {
		t.Fatalf("cleanup permitted without final proof: %v", err)
	}
	check(desk.syncFullProfileReturnedMail(ctx, server.ID))
	if proof, err := desk.fullProfileGmailProof(server.ID); err != nil {
		t.Fatal(err)
	} else if err := host.verifyFullProfileOwnedCleanup(desktop.ID, binding, proof); !errors.Is(err, store.ErrFullProfileOwnership) {
		t.Fatalf("cleanup permitted before attachment appeared on the Desk: %v", err)
	}
	group := "file/" + sha
	packet, err := host.fullProfileGroup(group)
	check(err)
	check(desk.applyFullProfileGroup(group, "", packet.Groups[group]))
	proof, err := desk.fullProfileGmailProof(server.ID)
	check(err)
	check(host.verifyFullProfileOwnedCleanup(desktop.ID, binding, proof))
	check(host.cleanupFullProfileOwned(desktop.ID, binding, proof))
	check(host.cleanupFullProfileOwned(desktop.ID, binding, proof))
	if known, err := host.store.KnownMessage(msg.MessageID); err != nil || known {
		t.Fatal("server retained the confirmed returned message")
	}
	if known, err := desk.store.KnownMessage(msg.MessageID); err != nil || !known {
		t.Fatal("last server letter is not on the Desk")
	}
	if _, err := os.Stat(serverFile.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("server retained the copied attachment bytes: %v", err)
	}
	restored, found := desk.store.FileBySHA(sha)
	if !found {
		t.Fatal("returned attachment has no Desk record")
	}
	copied, err := os.ReadFile(restored.Path)
	check(err)
	if !bytes.Equal(copied, data) {
		t.Fatal("returned attachment bytes changed")
	}
	if _, found := host.store.SecretValue(store.AccountSecretName(account)); found {
		t.Fatal("server retained the adopted Gmail credential")
	}
	check(desk.restoreFullProfileMail(server.ID))
	check(desk.restoreFullProfileMail(server.ID))
	if host.RequireMailSource(account) == nil || desk.RequireMailSource(deskAlias) != nil {
		t.Fatal("Gmail is not loaded exclusively by the original profile")
	}
}
