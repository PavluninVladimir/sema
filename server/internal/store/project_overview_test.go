package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestProjectCountsIncludesAllLinkedFormatsWithoutPageLimits(t *testing.T) {
	s := searchDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreatePersonalProject("WORK", "Проект"))
	must(s.CreatePersonalProject("OTHER", "Другой"))
	must(s.SavePersonalTask(PersonalTask{ID: "one", Title: "Текущая", Project: "WORK"}))
	must(s.SavePersonalTask(PersonalTask{ID: "two", Title: "Закрытая", Project: "WORK", Done: true}))
	must(s.SavePersonalTask(PersonalTask{ID: "three", Title: "Чужая", Project: "OTHER"}))
	must(s.SavePersonalTask(PersonalTask{ID: "four", Title: "Общая"}))

	must(s.SaveWikiPage(WikiPage{ID: "p1", Project: "WORK", Title: "Вики", Body: "первая редакция"}))
	must(s.SaveWikiPage(WikiPage{ID: "p1", Project: "WORK", Title: "Вики", Body: "вторая редакция", Version: 1}))
	must(s.SaveWikiPage(WikiPage{ID: "p2", Project: "WORK", Title: "Подстраница", Parent: "p1"}))
	must(s.SaveWikiPage(WikiPage{ID: "p3", Project: "OTHER", Title: "Чужая Вики"}))
	must(s.SaveWikiPage(WikiPage{ID: "p4", Title: "Общая Вики"}))

	for i := range 25 {
		f := &Attachment{Filename: fmt.Sprintf("Файл-%d.PDF", i), MIME: "application/pdf", Extracted: "содержимое"}
		must(s.InsertAttachment(f))
		must(s.IndexProjectDocument("WORK", f, f.Extracted))
		if i == 0 {
			must(s.IndexProjectDocument("WORK", f, f.Extracted))
			must(s.IndexProjectDocument("OTHER", f, f.Extracted))
		}
	}
	for _, spec := range []struct{ file, mime string }{
		{"документ.docx", ""}, {"таблица", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{"архив.zip", ""}, {"картинка", "image/png"}, {"файл", "application/octet-stream"},
	} {
		f := &Attachment{Filename: spec.file, MIME: spec.mime, Extracted: "содержимое"}
		must(s.InsertAttachment(f))
		must(s.IndexProjectDocument("WORK", f, f.Extracted))
	}
	unlinked := &Attachment{Filename: "Без проекта.pdf"}
	must(s.InsertAttachment(unlinked))

	got, err := s.ProjectCounts("WORK")
	must(err)
	want := ProjectOverviewCounts{Tasks: 2, Documents: 30, WikiPages: 2,
		Formats: []ProjectFormatCount{{"DOCX", 1}, {"PDF", 25}, {"PNG", 1}, {"XLSX", 1}, {"ZIP", 1}, {"Без формата", 1}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counts: %+v, want %+v", got, want)
	}

	got, err = s.ProjectCounts("OTHER")
	must(err)
	if got.Tasks != 1 || got.Documents != 1 || got.WikiPages != 1 {
		t.Fatalf("other project: %+v", got)
	}
	for _, id := range []string{"", "UNKNOWN"} {
		if _, err := s.ProjectCounts(id); !errors.Is(err, ErrWorkAccess) {
			t.Fatalf("unexpected access to project %q: %v", id, err)
		}
	}
}
