package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersonalSyncBetweenIndependentStores(t *testing.T) {
	ctx := context.Background()
	leftPath, rightPath := filepath.Join(t.TempDir(), "left.db"), filepath.Join(t.TempDir(), "right.db")
	open := func(path string) *Store {
		t.Helper()
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	left, right := open(leftPath), open(rightPath)
	check(left.CreatePersonalProject("p-one", "Первый"))
	check(right.CreatePersonalProject("p-two", "Второй"))
	check(left.SavePersonalTask(PersonalTask{ID: "z-parent", Project: "p-one", Title: "Проверка", Comments: "Комментарий"}))
	check(left.SavePersonalTask(PersonalTask{ID: "a-child", Parent: "z-parent", Project: "p-one", Title: "Подзадача"}))
	const diagram = "Описание\n\n```mermaid\ngraph LR\na --> b\n```"
	check(left.SaveWikiPage(WikiPage{ID: "z-page", Project: "p-one", Title: "Схема", Body: diagram}))
	check(left.SaveWikiPage(WikiPage{ID: "a-page", Parent: "z-page", Project: "p-one", Title: "Дочерняя страница"}))
	check(left.LinkWork("z-parent", "a-page", true))
	check(left.WikiLink("z-page", "a-page", true))
	check(left.SaveWikiPage(WikiPage{ID: "private-page", Title: "Служебное", Body: "password=not-for-sync"}))
	_, err := left.db.Exec("INSERT INTO tasks(title,schedule) VALUES('private-scheduled-task','sometimes')")
	check(err)
	preview, err := left.PersonalSyncPreview(ctx)
	check(err)
	if preview["Страницы Вики"] != 2 || preview["Личные задачи"] != 2 {
		t.Fatalf("preview = %v", preview)
	}
	var migrated bool
	check(left.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='personal_sync_identity')").Scan(&migrated))
	if migrated {
		t.Fatal("preview modified sync state")
	}

	export := func(from *Store, peer string) PersonalSyncBatch {
		t.Helper()
		b, err := from.ExportPersonalSync(ctx, peer)
		check(err)
		wire, err := json.Marshal(b)
		check(err)
		if strings.Contains(string(wire), "not-for-sync") || strings.Contains(string(wire), "private-scheduled-task") {
			t.Fatal("private data in wire payload")
		}
		var decoded PersonalSyncBatch
		check(json.Unmarshal(wire, &decoded))
		return decoded
	}
	apply := func(to *Store, peer string, b PersonalSyncBatch, applied, conflicts int) {
		t.Helper()
		got, err := to.ApplyPersonalSync(ctx, peer, b)
		check(err)
		if got.Applied != applied || got.Conflicts != conflicts {
			t.Fatalf("apply = %+v, want %d applied, %d conflicts", got, applied, conflicts)
		}
	}

	first := export(left, "right")
	apply(right, "left", first, 7, 0)
	apply(left, "right", export(right, "left"), 1, 0)
	task, err := right.PersonalTask("z-parent")
	check(err)
	if task.Comments != "Комментарий" {
		t.Fatalf("task was changed: %+v", task)
	}
	page, err := right.WikiPage("z-page")
	check(err)
	if page.Body != diagram {
		t.Fatalf("diagram was changed: %q", page.Body)
	}
	links, err := right.WorkLinks()
	check(err)
	if len(links) != 1 || links[0].Task != "z-parent" || links[0].Page != "a-page" {
		t.Fatalf("links = %+v", links)
	}
	check(right.Close())
	right = open(rightPath)
	apply(right, "left", first, 0, 0)

	task.Title = "Изменено на правом узле"
	check(right.SavePersonalTask(task))
	apply(left, "right", export(right, "left"), 1, 0)
	task, err = left.PersonalTask(task.ID)
	check(err)
	if task.Title != "Изменено на правом узле" {
		t.Fatal(task.Title)
	}
	apply(right, "left", export(left, "right"), 0, 0)
	check(left.Close())
	left = open(leftPath)

	child, err := left.PersonalTask("a-child")
	check(err)
	check(left.DeletePersonalTask(child.ID, child.Version))
	check(left.DeletePersonalTask(task.ID, task.Version))
	apply(right, "left", export(left, "right"), 3, 0)
	apply(right, "left", first, 0, 0)
	if _, err := right.PersonalTask(task.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old packet restored deleted task: %v", err)
	}
}

func TestPersonalSyncPreservesConcurrentEditAndDelete(t *testing.T) {
	ctx := context.Background()
	a, b := testStore(t), testStore(t)
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	require(a.SavePersonalTask(PersonalTask{ID: "task", Title: "Было"}))
	initial, err := a.ExportPersonalSync(ctx, "b")
	require(err)
	_, err = b.ApplyPersonalSync(ctx, "a", initial)
	require(err)
	ta, err := a.PersonalTask("task")
	require(err)
	tb, err := b.PersonalTask("task")
	require(err)
	tb.Comments = "Правка на втором узле"
	require(b.SavePersonalTask(tb))
	require(a.DeletePersonalTask(ta.ID, ta.Version))
	deleted, err := a.ExportPersonalSync(ctx, "b")
	require(err)
	edited, err := b.ExportPersonalSync(ctx, "a")
	require(err)
	for _, target := range []struct {
		st    *Store
		peer  string
		batch PersonalSyncBatch
	}{{a, "b", edited}, {b, "a", deleted}} {
		for range 2 {
			result, err := target.st.ApplyPersonalSync(ctx, target.peer, target.batch)
			require(err)
			if result.Conflicts != 1 || result.Applied != 0 {
				t.Fatal(result)
			}
		}
		conflicts, err := target.st.PersonalSyncConflicts(ctx, target.peer)
		require(err)
		if len(conflicts) != 1 || conflicts[0].ID != ta.ID {
			t.Fatalf("conflicts = %v", conflicts)
		}
	}
	if _, err := a.PersonalTask("task"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	got, err := b.PersonalTask("task")
	require(err)
	if got.Comments != tb.Comments {
		t.Fatal(got)
	}
}

func TestPersonalSyncRejectsMalformedBatchBeforeWrites(t *testing.T) {
	ctx := context.Background()
	source, target := testStore(t), testStore(t)
	if err := source.SaveWikiPage(WikiPage{ID: "page", Title: "Страница"}); err != nil {
		t.Fatal(err)
	}
	batch, err := source.ExportPersonalSync(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	batch.Records = append(batch.Records, PersonalSyncRecord{
		Kind: "secrets", ID: "external", Clock: batch.Records[0].Clock, Values: json.RawMessage(`["private"]`),
	})
	if _, err := target.ApplyPersonalSync(ctx, "source", batch); !errors.Is(err, ErrPersonalSync) {
		t.Fatal(err)
	}
	if _, err := target.WikiPage("page"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("batch partially committed: %v", err)
	}
}

func TestPersonalSyncProtectsUnsyncedProjectRelationships(t *testing.T) {
	ctx := context.Background()
	source, target := testStore(t), testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(source.CreatePersonalProject("project", "Проект"))
	initial, err := source.ExportPersonalSync(ctx, "target")
	check(err)
	_, err = target.ApplyPersonalSync(ctx, "source", initial)
	check(err)
	_, err = target.db.Exec("INSERT INTO project_files(project,file_id) VALUES('project',123)")
	check(err)
	_, err = source.db.Exec("DELETE FROM personal_projects WHERE id='project'")
	check(err)
	batch, err := source.ExportPersonalSync(ctx, "target")
	check(err)
	res, err := target.ApplyPersonalSync(ctx, "source", batch)
	check(err)
	if res.Applied != 0 || res.Conflicts != 1 {
		t.Fatal(res)
	}
	var linked bool
	check(target.db.QueryRow("SELECT EXISTS(SELECT 1 FROM project_files WHERE project='project' AND file_id=123)").Scan(&linked))
	if !linked {
		t.Fatal("local file link was removed")
	}
}
