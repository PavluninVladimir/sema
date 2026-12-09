package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// TestWeChatMessagesBecomeChatFeed — пункт WeChat в «Чатах» ведёт в
// переписку: сообщения собеседника лежат в чате Сёмы пузырями, повторный
// проход их не удваивает, а реплика, написанная из чата, второй раз не
// появляется.
func TestWeChatMessagesBecomeChatFeed(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const session = `{"UIN":1,"Username":"synthetic","DeviceID":"MDEyMzQ1Njc4OWFiY2RlZg==","SessionKey":"MDEyMzQ1Njc4OWFiY2RlZg==","ClientVersion":-227271398}`
	const account, alice, team = "synthetic", "alice", "team@chatroom"
	must(st.SaveSecret(&store.Secret{Name: wechatSecret, Kind: store.SecretOAuth}, session))
	must(st.CommitWeChatContacts(ctx, account, nil, []byte{1}, []store.WeChatContact{
		{Peer: alice, Title: "Алиса"}, {Peer: team, Title: "Команда"}, {Peer: "wxid_bob", Title: "Боб"}, {Peer: "quiet", Title: "Молчун"},
	}))
	must(st.SetWeChatCollect(ctx, account, alice, true))
	must(st.SetWeChatCollect(ctx, account, team, true))
	must(st.SetWeChatSend(ctx, account, alice, true))
	// две отправки Сёмы: из чата (уже в ленте) и автоответ
	must(st.BeginWeChatSend(ctx, account, alice, 7, wechatChatOp+"1:abc"))
	must(st.EndWeChatSend(ctx, account, 7, "confirmed", "101"))
	must(st.BeginWeChatSend(ctx, account, alice, 8, "auto-1"))
	must(st.EndWeChatSend(ctx, account, 8, "confirmed", "102"))

	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	msg := func(peer, id string, kind int32, out bool, body string, min int) store.WeChatMessage {
		return store.WeChatMessage{Peer: peer, ID: id, Kind: kind, Outgoing: out, Body: []byte(body), At: at.Add(time.Duration(min) * time.Minute)}
	}
	must(st.CommitWeChatBatch(ctx, account, nil, []byte{1}, store.WeChatBatch{Messages: []store.WeChatMessage{
		msg(alice, "server:1", 1, false, "Привет", 0),
		msg(alice, "server:100", 1, true, "С телефона", 1),
		msg(alice, "server:101", 1, true, "Из чата Сёмы", 2),
		msg(alice, "server:102", 1, true, "Автоответ", 3),
		msg(alice, "server:2", 34, false, "", 4),
		msg(team, "server:3", 1, false, "wxid_bob:\nВсем привет", 5),
		msg("quiet", "server:4", 1, false, "не читаем", 6),
	}}))

	must(e.wechatMirrorPass(ctx, account))
	must(e.wechatMirrorPass(ctx, account)) // повтор ничего не добавляет

	ids, err := e.WeChatChatIDs(ctx)
	must(err)
	if _, ok := ids["quiet"]; ok || len(ids) != 2 {
		t.Fatalf("чаты заведены не тем собеседникам: %v", ids)
	}
	aliceChat, err := st.Chat(ids[alice])
	must(err)
	if aliceChat.Title != "WeChat · Алиса" {
		t.Fatalf("название чата: %q", aliceChat.Title)
	}
	msgs, err := st.ChatMsgs(ids[alice], 50)
	must(err)
	var got []string
	for _, m := range msgs {
		got = append(got, m.Role+":"+m.Content)
	}
	want := []string{"peer:Привет", "user:С телефона", "sent:Автоответ", "peer:[голосовое сообщение]"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("лента Алисы:\n got %q\nwant %q", got, want)
	}
	if !msgs[0].At.Equal(at) {
		t.Fatalf("время сообщения не из WeChat: %v", msgs[0].At)
	}
	teamMsgs, err := st.ChatMsgs(ids[team], 50)
	must(err)
	if len(teamMsgs) != 1 || teamMsgs[0].Author != "Боб" || teamMsgs[0].Content != "Всем привет" {
		t.Fatalf("автор в группе не разобран: %+v", teamMsgs)
	}
	if peer, ok := e.WeChatPeerOfChat(ids[team]); !ok || peer.Peer != team {
		t.Fatalf("чат не узнаёт собеседника: %+v %v", peer, ok)
	}
	if !e.isMessengerChat(ids[alice]) {
		t.Fatal("переписка WeChat не считается разговором с собеседником")
	}

	// ветка «Сёма» у переписки: облачная модель текста не видит ни в
	// хвосте родителя, ни в заметке-якоре; своя доверенная — видит
	const remote, local = "wx-remote", "wx-local"
	must(e.AddModel(ModelConf{Name: remote, Type: "openai", BaseURL: "https://example.com/v1", Model: "m", Trusted: true}))
	must(e.AddModel(ModelConf{Name: local, Type: "openai", BaseURL: "http://127.0.0.1:11434/v1", Model: "m", Trusted: true}))
	anchor := teamMsgs[0].ID
	thread, err := e.ThreadFromMsg(anchor)
	must(err)
	notes, _ := st.ChatMsgs(thread, 10)
	if len(notes) != 1 || strings.Contains(notes[0].Content, "Всем привет") {
		t.Fatalf("текст WeChat попал в историю ветки: %+v", notes)
	}
	if got := e.threadContext(thread, remote); strings.Contains(got, "Всем привет") || !strings.Contains(got, "hidden") {
		t.Fatalf("облачная модель видит переписку WeChat:\n%s", got)
	}
	if got := e.threadContext(thread, local); !strings.Contains(got, "Всем привет") {
		t.Fatalf("своя доверенная модель не видит якорь:\n%s", got)
	}

	// в группу писать не разрешено: отказ с подсказкой, в ленте ничего
	if _, err := e.SendMessageTo(ids[team], "Добрый день"); err == nil || !strings.Contains(err.Error(), "Писать первым") {
		t.Fatalf("отправка без права: %v", err)
	}
	teamMsgs, _ = st.ChatMsgs(ids[team], 50)
	if len(teamMsgs) != 1 {
		t.Fatalf("неотправленное легло в ленту: %+v", teamMsgs)
	}

	// чат удалили — при следующем проходе заводится новый с историей
	must(st.DeleteChat(ids[alice]))
	must(e.wechatMirrorPass(ctx, account))
	ids2, err := e.WeChatChatIDs(ctx)
	must(err)
	if ids2[alice] == ids[alice] {
		t.Fatal("удалённый чат не заведён заново")
	}
	again, _ := st.ChatMsgs(ids2[alice], 50)
	if len(again) != 4 {
		t.Fatalf("история в новом чате: %d сообщений", len(again))
	}
}

func TestWeChatSendErrorNamesTheRight(t *testing.T) {
	err := wechatSendError(store.WeChatChat{Peer: "p", Title: "Иван"}, store.ErrWeChatSendDenied)
	if !strings.Contains(err.Error(), "«Иван»") || !strings.Contains(err.Error(), "Писать первым") {
		t.Fatalf("непонятный отказ: %v", err)
	}
	other := errors.New("сеть")
	if wechatSendError(store.WeChatChat{}, other) != other {
		t.Fatal("чужая ошибка подменена")
	}
}
