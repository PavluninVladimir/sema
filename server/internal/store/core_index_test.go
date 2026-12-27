package store

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

func TestCoreProjection(t *testing.T) {
	s := searchDB(t)
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	find := func(src, q string, n int) CoreItem {
		t.Helper()
		vs, err := s.SearchCore(ctx, CoreFilter{Sources: []string{src}}, q, "", nil, 10)
		if err != nil || len(vs) != n {
			t.Fatalf("%s %q expected=%d got=%v err=%v", src, q, n, vs, err)
		}
		if n > 0 {
			return vs[0]
		}
		return CoreItem{}
	}
	exec("INSERT INTO wiki_pages(id,title,body,updated) VALUES('a','Вики','бюджет',1)")
	v := find("wiki", "бюджет", 1)
	find("mail", "бюджет", 0)
	if err := s.SaveCoreVector(ctx, v, "local", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	vec := func(model string, want int) {
		t.Helper()
		vs, err := s.SearchCore(ctx, CoreFilter{Sources: []string{"wiki"}}, "затраты", model, []float32{1, 0}, 4)
		if err != nil || len(vs) != want {
			t.Fatal(vs, err)
		}
	}
	vec("local", 1)
	vec("other", 0)
	exec("UPDATE wiki_pages SET updated=2")
	vec("local", 1)
	exec("UPDATE wiki_pages SET body='расходы'")
	find("wiki", "бюджет", 0)
	find("wiki", "расходы", 1)
	if err := s.SaveCoreVector(ctx, v, "local", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	vec("local", 0)
	exec("DELETE FROM wiki_pages")
	find("wiki", "расходы", 0)
	exec("INSERT INTO personal_tasks(id,title) VALUES('t','покупка'); INSERT INTO personal_projects(id,name) VALUES('p','склад')")
	find("personal", "покупка", 1)
	find("projects", "склад", 1)
	exec("INSERT INTO chats(id) VALUES(11); INSERT INTO chat_msgs(chat_id,role,content) VALUES(11,'user','диалог'),(11,'tool','секрет')")
	find("chat", "диалог", 0)
	for _, q := range []string{"диалог", "секрет"} {
		vs, err := s.SearchCore(ctx, CoreFilter{Sources: []string{"chat"}, ChatID: "11"}, q, "", nil, 3)
		if err != nil || (len(vs) == 1) != (q == "диалог") {
			t.Fatal(vs, err)
		}
	}
	exec(`INSERT INTO calendar_events(id,calendar,remote_id,revision,date_only,start_at,end_at,content) VALUES('e','c','r',1,1,'2026-01-01','2026-01-02','{"Title":"обсуждение","Place":"Самара"}')`)
	find("calendar", "Самара", 1)
	exec("UPDATE calendar_events SET visible=0")
	find("calendar", "Самара", 0)
	now := time.Now()
	to := now.AddDate(0, 0, 1)
	if err := s.IndexMeetings("a", now, to, []calendar.Event{{ID: "ews-1", Title: "переговоры", Start: now, End: to}}); err != nil {
		t.Fatal(err)
	}
	find("calendar", "переговоры", 1)
	if err := s.IndexMeetings("a", now, to, nil); err != nil {
		t.Fatal(err)
	}
	find("calendar", "переговоры", 0)
}
func TestCoreMail(t *testing.T) {
	s := searchDB(t)
	ctx := context.Background()
	f := CoreFilter{Sources: []string{"mail"}}
	find := func(q string, n int) {
		t.Helper()
		vs, err := s.SearchCore(ctx, f, q, "", nil, 10)
		if err != nil || len(vs) != n {
			t.Fatal(q, vs, err)
		}
	}
	for _, box := range []string{"work", "home"} {
		for _, body := range []string{"", "содержимое", ""} {
			if err := s.IndexLiveMail(box, []CoreItem{{Ref: "<foo@test>", Title: "отчёт", Body: body}}, time.Hour); err != nil {
				t.Fatal(err)
			}
		}
	}
	find("содержимое", 2)
	f.Scope = "work"
	find("содержимое", 1)
	m := &Message{Account: "work", MessageID: "<foo@test>", Date: time.Now(), Subject: "отчёт", Snippet: "анонс"}
	if ok, err := s.InsertMessageOnce(m); !ok || err != nil {
		t.Fatal(ok, err)
	}
	find("отчёт", 1)
	if err := s.ForgetLiveCore("home"); err != nil {
		t.Fatal(err)
	}
	f.Scope = ""
	find("отчёт", 1)
	if _, err := s.db.Exec("INSERT INTO message_bodies(message_id,text) VALUES(?,?)", m.ID, "подробности"); err != nil {
		t.Fatal(err)
	}
	find("подробности", 1)
	if _, err := s.db.Exec("DELETE FROM message_bodies;DELETE FROM messages"); err != nil {
		t.Fatal(err)
	}
	find("отчёт", 0)
	find("подробности", 0)
	if _, err := s.db.Exec("INSERT INTO wiki_pages(id,title,body,updated) VALUES('a','название','страница',1);DELETE FROM core_items;UPDATE core_progress SET until_row=1 WHERE name='wiki_pages'"); err != nil {
		t.Fatal(err)
	}
	if more, err := s.BackfillCore(ctx); err != nil || !more {
		t.Fatal(more, err)
	}
	f.Sources = []string{"wiki"}
	find("страница", 1)
}

func TestCoreExpiryAndAttachment(t *testing.T) {
	s := searchDB(t)
	ctx := context.Background()
	f := CoreFilter{Sources: []string{"mail", "files"}}
	check := func(q string, n int) {
		t.Helper()
		vs, err := s.SearchCore(ctx, f, q, "", nil, 2)
		if err != nil || len(vs) != n {
			t.Fatal(q, vs, err)
		}
	}
	if err := s.IndexLiveMail("local", []CoreItem{{Ref: "<letter@test>", Title: "Срочное"}}, time.Hour); err != nil {
		t.Fatal(err)
	}
	check("срочное", 1)
	if _, err := s.db.Exec("UPDATE core_items SET expires=unixepoch()-1"); err != nil {
		t.Fatal(err)
	}
	check("срочное", 0)
	if err := s.ExpireCore(); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow("SELECT count(*) FROM core_fts WHERE core_fts MATCH 'срочное'").Scan(&left); err != nil || left != 0 {
		t.Fatal(err, left)
	}
	m := &Message{Account: "office", MessageID: "<work@test>", Date: time.Now(), Subject: "Расчёт"}
	if _, err := s.InsertMessageOnce(m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO attachments(message_id,filename,path,extracted) VALUES(?,'example.pdf','file','квартал')", m.ID); err != nil {
		t.Fatal(err)
	}
	check("квартал", 1)
	if _, err := s.db.Exec("UPDATE attachments SET extracted='полугодие'"); err != nil {
		t.Fatal(err)
	}
	check("квартал", 0)
	check("полугодие", 1)
	if _, err := s.db.Exec("DELETE FROM attachments"); err != nil {
		t.Fatal(err)
	}
	check("полугодие", 0)
}

func BenchmarkCoreLiveFolder(b *testing.B) {
	st, err := Open(b.TempDir() + "/bench.db")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	rows := make([]CoreItem, 100)
	for i := range rows {
		rows[i] = CoreItem{Ref: strconv.Itoa(i) + "@test", Title: "Совещание по планированию квартала"}
	}
	if err := st.IndexLiveMail("local", rows, time.Hour); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.IndexLiveMail("local", rows, time.Hour); err != nil {
			b.Fatal(err)
		}
	}
}
