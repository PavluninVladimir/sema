package store

import (
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestMailProjectLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mail.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreatePersonalProject("p1", "Сёма"))
	must(s.CreatePersonalProject("p2", "Студия"))
	msg := func(a string) *Message {
		m := &Message{Account: a, MessageID: a, Date: time.Now(), Subject: a, Status: StatusInboxOK, Direction: "in"}
		must(s.InsertMessage(m))
		return m
	}
	a, b := msg("one"), msg("two")
	f := &Attachment{MessageID: a.ID, Filename: "plan.pdf"}
	other := &Attachment{MessageID: b.ID, Filename: "other.docx"}
	must(s.InsertAttachment(f))
	must(s.InsertAttachment(other))
	must(s.AddFileSource(f.ID, "mail", strconv.FormatInt(b.ID, 10), b.Account))
	files, err := s.MailProjectFiles(b.ID)
	must(err)
	if len(files) != 2 || files[0].ID != f.ID {
		t.Fatal(files)
	}
	if err = s.LinkMailProject("p1", a.ID, []int64{f.ID, other.ID}); !errors.Is(err, ErrMailProjectChanged) {
		t.Fatal("чужой файл", err)
	}
	if err = s.LinkMailProject("missing", a.ID, nil); !errors.Is(err, ErrMailProjectChanged) {
		t.Fatal("проект", err)
	}
	checkCount := func(project string, n int) {
		t.Helper()
		rows, e := s.ProjectMaterials(project)
		must(e)
		if len(rows) != n {
			t.Fatalf("%s: %v, ожидалось %d", project, rows, n)
		}
	}
	checkCount("p1", 0)
	must(s.LinkMailProject("p1", a.ID, []int64{f.ID}))
	must(s.LinkMailProject("p1", a.ID, []int64{f.ID}))
	q, err := s.UnlinkedIncomingPage("", "", 0, 20)
	must(err)
	if len(q) != 1 || q[0].ID != b.ID {
		t.Fatal(q)
	}
	must(s.LinkMailProject("p1", b.ID, []int64{f.ID}))
	must(s.LinkMailProject("p2", b.ID, []int64{f.ID}))
	checkCount("p1", 3)
	checkCount("p2", 2)
	s.Close()
	s, err = Open(path)
	must(err)
	checkCount("p1", 3)
	must(s.UnlinkProjectMaterial("p1", "mail", a.ID))
	checkCount("p1", 2)
	must(s.UnlinkProjectMaterial("p1", "file", f.ID))
	checkCount("p1", 1)
	checkCount("p2", 2)
	n, _ := s.AttachmentStats()
	if n != 2 {
		t.Fatal(n)
	}
	must(s.LinkMailProject("p1", b.ID, []int64{other.ID}))
	must(s.MergeFileInto(other.ID, f.ID))
	links, e := s.ProjectMaterials("p1")
	must(e)
	if len(links) != 2 || links[1].ID != f.ID {
		t.Fatal(links)
	}
	must(s.DeleteAttachment(f.ID))
	checkCount("p1", 1)
	checkCount("p2", 1)
}

func TestMailProjectLegacySourceMerge(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := &Message{Account: "legacy", MessageID: "legacy@test", Date: time.Now(), Status: StatusInboxOK, Direction: "in"}
	if err = s.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	old, keep := &Attachment{MessageID: m.ID, Filename: "legacy.pdf"}, &Attachment{Filename: "original.pdf"}
	for _, f := range []*Attachment{old, keep} {
		if err = s.InsertAttachment(f); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.MergeFileInto(old.ID, keep.ID+1); err == nil {
		t.Fatal("слияние с отсутствующим оригиналом")
	}
	if err = s.MergeFileInto(old.ID, keep.ID); err != nil {
		t.Fatal(err)
	}
	files, err := s.MailProjectFiles(m.ID)
	if err != nil || len(files) != 1 || files[0].ID != keep.ID {
		t.Fatal(files, err)
	}
}
