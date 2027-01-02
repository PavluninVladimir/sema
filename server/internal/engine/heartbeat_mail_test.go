package engine

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/embed"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestScheduledMailReceivesWithoutModel(t *testing.T) {
	e, st, provider := ewsEngine(t)
	ctx := t.Context()
	if mailReady, modelReady := e.Configured(); !mailReady || modelReady {
		t.Fatal("нужен настроенный ящик без модели")
	}
	e.embedder = embed.New("http://127.0.0.1:1", "test", "")
	if err := st.AddRule("sender", "sender@example.test", "spam"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetWhitelistOnly(true); err != nil {
		t.Fatal(err)
	}
	if err := e.SetTranslateOn(true); err != nil {
		t.Fatal(err)
	}
	const fileText = "Содержимое вложения"
	const bodyText = "Полный текст письма"
	raw, err := mail.Build(mail.Message{
		From: "sender@example.test", To: []string{ewsBox}, Subject: "Без модели",
		Text: bodyText, HTML: "<p>" + bodyText + "</p>",
		Files: []mail.OutgoingFile{{Name: "note.txt", Data: []byte(fileText)}},
		ID:    "<no-model@example.test>", Date: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	mime := strings.Replace(string(raw), "Content-Type: application/octet-stream", "Content-Type: text/plain", 1)
	itemID := provider.AddMessage("inbox", mime, false, time.Now())
	e.ensureBuiltinTasks()
	tasks, err := st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	run := func(worker string) string {
		t.Helper()
		for _, task := range tasks {
			if task.System != worker {
				continue
			}
			e.runTask(ctx, task, true)
			saved, err := st.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			return saved.LastResult
		}
		t.Fatalf("нет воркера %s", worker)
		return ""
	}

	if err := os.WriteFile(filepath.Join(e.conf.Data, bindingMarker), []byte("тестовая копия"), 0600); err != nil {
		t.Fatal(err)
	}
	provider.ResetOps()
	for _, worker := range []string{WorkerPoll, WorkerArchive, WorkerAttachments} {
		if got := run(worker); !strings.Contains(got, "ждёт привязки") {
			t.Errorf("%s во время привязки: %q", worker, got)
		}
	}
	if ops := provider.Ops(); len(ops) != 0 {
		t.Fatalf("почта дошла до Exchange до привязки: %v", ops)
	}
	if err := e.ConfirmBinding(); err != nil {
		t.Fatal(err)
	}

	st.SetSourceDesk(true)
	if err := st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: ewsBox, Executor: "server", Mode: "query"}); err != nil {
		t.Fatal(err)
	}
	run(WorkerPoll)
	if ops := provider.Ops(); len(ops) != 0 {
		t.Fatalf("опрос обратился к ящику другого исполнителя: %v", ops)
	}
	if err := st.SetSourceRoute(store.SourceRoute{Kind: "mail", ID: ewsBox, Executor: "local", Mode: "query"}); err != nil {
		t.Fatal(err)
	}

	if got := run(WorkerPoll); !strings.Contains(got, "новых писем: 2") {
		t.Fatalf("опрос: %q", got)
	}
	msgs, err := st.MessagesFromSender("sender@example.test", 10)
	if err != nil || len(msgs) != 1 || msgs[0].Status != store.StatusInboxOK {
		t.Fatalf("полученные письма: %+v, %v", msgs, err)
	}
	msg := msgs[0]
	if got := run(WorkerFolders); !strings.Contains(got, "не хватает модели") {
		t.Errorf("перенос писем: %q", got)
	}
	if got := run(WorkerPurge); !strings.Contains(got, "не хватает модели") {
		t.Errorf("очистка спама: %q", got)
	}
	run(WorkerArchive)
	run(WorkerAttachments)

	bodies, err := st.Bodies([]int64{msg.ID})
	if err != nil || !strings.Contains(bodies[msg.ID].Text, bodyText) || !strings.Contains(bodies[msg.ID].HTML, bodyText) {
		t.Fatalf("архив: %+v, %v", bodies, err)
	}
	atts, err := st.AttachmentsOfMessage(msg.ID)
	if err != nil || len(atts) != 1 || atts[0].Filename != "note.txt" || atts[0].Extracted != fileText {
		t.Fatalf("вложения: %+v, %v", atts, err)
	}
	data, err := e.FileBytes(atts[0])
	if err != nil || string(data) != fileText {
		t.Fatalf("содержимое файла: %q, %v", data, err)
	}
	if n, lastErr := e.VectorsNotBuilt(); n != 0 || lastErr != "" {
		t.Errorf("вызван эмбеддер: %d, %q", n, lastErr)
	}
	if st.HasWork(WorkTranslate, strconv.FormatInt(msg.ID, 10)) || st.HasWork(WorkFileParse, strconv.FormatInt(atts[0].ID, 10)) {
		t.Error("получение без модели породило очередь разбора")
	}
	item := provider.Item(itemID)
	if item == nil || item.Folder != provider.FolderID("inbox") || item.Read || item.Deleted {
		t.Fatalf("письмо изменилось на сервере: %+v", item)
	}
}

func TestScheduledMailDefersWithoutRecordingARun(t *testing.T) {
	for _, worker := range []string{WorkerPoll, WorkerBackfill, WorkerFolders} {
		t.Run(worker, func(t *testing.T) {
			e, st := newTestEngine(t, "test", &fakeProvider{})
			e.conf.Mail.Name = "test"
			e.conf.Mail.Username = "test@example.test"
			e.conf.Mail.IMAPHost = "127.0.0.1"
			task := &store.Task{Title: worker, System: worker, Schedule: "каждые 20 с", Enabled: true}
			if err := st.CreateTask(task); err != nil {
				t.Fatal(err)
			}
			e.mu.Lock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				e.runTask(context.Background(), task, true)
			}()
			select {
			case <-done:
				e.mu.Unlock()
			case <-time.After(time.Second):
				e.mu.Unlock()
				<-done
				t.Fatal("фоновая задача ждёт блокировку внутри запуска")
			}
			saved, err := st.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			runs, err := st.UsageOfConsumer(TaskConsumer(task), 10)
			if err != nil || len(runs) != 0 || !saved.LastRun.IsZero() {
				t.Fatalf("ожидание записано как выполнение: %v, %d запусков, %v", saved.LastRun, len(runs), err)
			}

			e.runTask(context.Background(), saved, true)
			saved, err = st.Task(task.ID)
			if err != nil || saved.LastRun.IsZero() {
				t.Fatalf("готовая задача не выполнилась после освобождения: %+v, %v", saved, err)
			}
		})
	}
}
