package store

import (
	"context"
	"testing"
)

func TestProjectDocumentsScopedBeforeRanking(t *testing.T) {
	s := searchDB(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreatePersonalProject("a", "Альфа"))
	must(s.CreatePersonalProject("b", "Бета"))
	var linked int64
	for _, project := range []string{"a", "b"} {
		f := &Attachment{Filename: project + ".pdf", Extracted: "маяк"}
		must(s.InsertAttachment(f))
		must(s.IndexProjectDocument(project, f, f.Extracted))
		if project == "a" {
			linked = f.ID
		}
	}
	all, err := s.SearchCore(ctx, CoreFilter{Sources: []string{"files"}}, "маяк", "", nil, 10)
	must(err)
	if len(all) != 2 {
		t.Fatal(all)
	}
	for _, item := range all {
		must(s.SaveCoreVector(ctx, item, "local", []float32{1, 0}))
	}
	for _, q := range []string{"маяк", "другое"} {
		hits, err := s.SearchCore(ctx, CoreFilter{Sources: []string{"files"}, FileProject: "a"}, q, "local", []float32{1, 0}, 1)
		must(err)
		if len(hits) != 1 || hits[0].Title != "a.pdf" {
			t.Fatal(q, hits)
		}
	}
	must(s.UnlinkProjectMaterial("a", "file", linked))
	hits, err := s.SearchCore(ctx, CoreFilter{Sources: []string{"files"}, FileProject: "a"}, "маяк", "local", []float32{1, 0}, 10)
	must(err)
	if len(hits) != 0 {
		t.Fatal(hits)
	}
}
