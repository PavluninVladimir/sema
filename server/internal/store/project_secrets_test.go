package store

import (
	"context"
	"errors"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

func TestProjectSecretLinksLocalToProfile(t *testing.T) {
	ctx := context.Background()
	source, target := testStore(t), testStore(t)
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const project, record = "project", "test-token"
	require(source.CreatePersonalProject(project, "Project"))
	initial, err := source.ExportPersonalSync(ctx, "target")
	require(err)
	_, err = target.ApplyPersonalSync(ctx, "source", initial)
	require(err)
	_, err = target.db.Exec("INSERT INTO secrets(name,kind,value,created) VALUES(?,?,'test-only','')", record, SecretToken)
	require(err)
	require(target.SetProjectSecret(project, record, true))

	personal, err := target.ExportPersonalSync(ctx, "source")
	require(err)
	for _, change := range personal.Records {
		if change.ID == record || change.Ref == record {
			t.Fatal("secret link exported through personal sync")
		}
	}
	_, err = source.db.Exec("DELETE FROM personal_projects WHERE id=?", project)
	require(err)
	batch, err := source.ExportPersonalSync(ctx, "target")
	require(err)
	result, err := target.ApplyPersonalSync(ctx, "source", batch)
	require(err)
	if result.Applied != 0 || result.Conflicts != 1 {
		t.Fatalf("remote deletion did not protect local link: %+v", result)
	}
	links, err := target.ProjectSecrets(project, true)
	require(err)
	if len(links) != 1 || links[0].ID != record {
		t.Fatalf("local link lost: %+v", links)
	}
	_, err = target.db.Exec("DELETE FROM personal_projects WHERE id=?", project)
	require(err)
	require(target.CreatePersonalProject(project, "New project"))
	links, err = target.ProjectSecrets(project, true)
	require(err)
	if len(links) != 0 {
		t.Fatalf("new project inherited obsolete links: %+v", links)
	}
	if _, ok := target.Secret(record); !ok {
		t.Fatal("deleting the project deleted the source record")
	}
}

func TestAddProjectPersonalItemRollsBackMissingProject(t *testing.T) {
	st := testStore(t)
	box, err := secret.New("test-only key")
	if err != nil {
		t.Fatal(err)
	}
	st.UseSecretBox(box)
	item := PersonalItem{Kind: "login", Title: "Test password", Fields: map[string]string{"password": "test-only"}}
	if err := st.AddProjectPersonalItem("missing", item); !errors.Is(err, ErrWorkAccess) {
		t.Fatalf("wrong error: %v", err)
	}
	items, err := st.PersonalItems()
	if err != nil || len(items) != 0 {
		t.Fatalf("failed transaction created an orphan: %v", err)
	}
}

func TestProjectPersonalItemReplacementDate(t *testing.T) {
	st := testStore(t)
	box, err := secret.New("fixture encryption key")
	if err != nil {
		t.Fatal(err)
	}
	st.UseSecretBox(box)
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	require(st.CreatePersonalProject("one", "One"))
	require(st.CreatePersonalProject("two", "Two"))
	require(st.CreatePersonalProject("three", "Three"))
	for _, kind := range []string{"note", "login"} {
		item := PersonalItem{Kind: kind, Title: kind, Fields: map[string]string{"value": "fixture-payload"}}
		for _, invalid := range []string{"2027-2-01", "2027-02-29", "2028-02-29T00:00:00Z", "0000-01-01"} {
			item.ReplaceBy = invalid
			if err := st.AddProjectPersonalItem("one", item); !errors.Is(err, ErrPersonalItemReplaceBy) {
				t.Fatalf("invalid replacement accepted: %v", err)
			}
		}
		item.ReplaceBy = "2028-02-29"
		if kind == "note" {
			item.ReplaceBy = "" // old records omit both the new fields
		}
		require(st.AddProjectPersonalItem("one", item))
		all, err := st.PersonalItems()
		require(err)
		var id string
		for _, entry := range all {
			if entry.Kind == kind {
				id = entry.ID
			}
		}
		require(st.SetProjectSecret("two", id, true))
		first, err := st.PersonalProjectItem("one", id)
		require(err)
		if first.Version != 0 || first.ReplaceBy != item.ReplaceBy {
			t.Fatal("creation did not preserve the optional date")
		}
		if _, err := st.PersonalProjectItem("three", id); !errors.Is(err, ErrWorkAccess) {
			t.Fatalf("unlinked read: %v", err)
		}
		first.ReplaceBy = "2029-01-02"
		require(st.UpdateProjectPersonalItem("one", id, 0, first))
		if err := st.UpdateProjectPersonalItem("one", id, 0, first); !errors.Is(err, ErrPersonalItemConflict) {
			t.Fatalf("stale edit: %v", err)
		}
		list, err := st.ProjectSecrets("two", true)
		require(err)
		found := false
		for _, row := range list {
			found = found || row.ID == id && row.ReplaceBy == first.ReplaceBy
		}
		if !found {
			t.Fatal("other project lost the link or date")
		}
		current, err := st.PersonalProjectItem("two", id)
		require(err)
		if current.ID != id || current.Version != 1 || current.Fields["value"] != item.Fields["value"] {
			t.Fatal("change did not preserve record identity or fields")
		}
		current.ReplaceBy = ""
		require(st.UpdateProjectPersonalItem("two", id, 1, current))
		cleared, err := st.PersonalProjectItem("one", id)
		require(err)
		if cleared.ReplaceBy != "" || cleared.Version != 2 {
			t.Fatal("date was not removed")
		}
	}
}
