package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func projectPDF() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	draw := "BT /F1 14 Tf 50 700 Td (ArchiveKeyword) Tj ET"
	var offsets []int
	for i, obj := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw),
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", start)
	return b.Bytes()
}

func TestProjectDocumentsLocalExtraction(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	ctx := context.Background()
	if err := st.CreatePersonalProject("p", "Проект"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, part, xml, word string }{
		{"План.docx", "word/document.xml", "<document><p><t>Бюджетирование</t></p></document>", "бюджетирование"},
		{"Итог.xlsx", "xl/worksheets/sheet1.xml", "<worksheet><row><c><v>42809</v></c></row></worksheet>", "42809"},
		{"Акт.PDF", "", "", "ArchiveKeyword"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var buf bytes.Buffer
			if test.part == "" {
				if !havePdftotext {
					t.Skip("нет pdftotext")
				}
				buf.Write(projectPDF())
			} else {
				w := zip.NewWriter(&buf)
				f, err := w.Create(test.part)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.Write([]byte(test.xml)); err != nil {
					t.Fatal(err)
				}
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			a := &store.Attachment{Filename: test.name, Path: filepath.Join(t.TempDir(), "blob"), Size: int64(buf.Len())}
			if err := os.WriteFile(a.Path, buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertAttachment(a); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := e.ImportProjectDocument(ctx, "p", a.ID); err != nil {
					t.Fatal(err)
				}
			}
			result, err := e.QueryProjectDocuments(ctx, "p", test.word, false)
			if err != nil || len(result.Evidence) != 1 || result.Evidence[0].Title != test.name {
				t.Fatal(err, result)
			}
			data, err := e.FileBytes(a)
			if err != nil || !bytes.Equal(data, buf.Bytes()) {
				t.Fatal("оригинал изменён", err)
			}
		})
	}
	bad := &store.Attachment{Filename: "broken.docx", Path: filepath.Join(t.TempDir(), "broken.docx")}
	if err := os.WriteFile(bad.Path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertAttachment(bad); err != nil {
		t.Fatal(err)
	}
	if err := e.ImportProjectDocument(ctx, "p", bad.ID); err == nil {
		t.Fatal("повреждённый архив")
	}
}

func TestProjectDocumentsRAG(t *testing.T) {
	fake := &fakeProvider{answer: "Результат [1]"}
	e, st := newTestEngine(t, "локальная", fake)
	if err := e.SetActiveProvider("локальная"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, p := range []string{"p", "q"} {
		if err := st.CreatePersonalProject(p, p); err != nil {
			t.Fatal(err)
		}
		a := &store.Attachment{Filename: p + ".docx", Extracted: strings.Repeat("Текст ", 550) + "Искомое " + p + "-only"}
		if err := st.InsertAttachment(a); err != nil {
			t.Fatal(err)
		}
		if err := e.ImportProjectDocument(ctx, p, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.QueryProjectDocuments(ctx, "", "Искомое", true); err == nil {
		t.Fatal("нет проекта")
	}
	for _, test := range []struct {
		base             string
		trusted, allowed bool
	}{
		{"https://example.org", true, false}, {"http://127.0.0.1:8080/v1", false, false}, {"http://127.0.0.1:8080/v1", true, true},
	} {
		if err := e.saveUserModels([]ModelConf{{Name: "локальная", Type: "openai", BaseURL: test.base, Trusted: test.trusted}}); err != nil {
			t.Fatal(err)
		}
		result, err := e.QueryProjectDocuments(ctx, "p", "Искомое", true)
		if err != nil || len(result.Evidence) != 1 || !strings.Contains(result.Evidence[0].Body, "p-only") {
			t.Fatal(err, result)
		}
		if test.allowed {
			if fake.calls != 1 || result.Answer != fake.answer || !strings.Contains(fake.last, "p-only") || strings.Contains(fake.last, "q-only") {
				t.Fatal(fake.calls, result.Notice)
			}
		} else if fake.calls != 0 || result.Notice == "" {
			t.Fatal("ответ вне доверенного локального контура")
		}
	}
}
