package engine

// Переписка WeChat — в чатах Сёмы, как у Telegram и MAX. До этого пункт
// WeChat в меню «Чаты» открывал экран настроек собеседника, а сами
// сообщения лежали в самом низу, под входом, правами и пересылкой, строками
// без пузырей (9 декабря 2026 владелец не нашёл их вовсе). Теперь у
// собеседника, которого Сёма читает, свой чат «WeChat · Имя»: входящие —
// пузырями слева, написанное в поле ввода уходит собеседнику сразу, без
// модели, «Сёма, …» зовёт Сёму в ветку. Настройки — кнопкой из чата.
//
// Сообщения переносятся из wechat_messages после каждого прохода сбора:
// хранилище WeChat остаётся источником правды (пересылка, автоответы и
// модули читают его), чат — лента для человека.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// WeChatChatPrefix — приставка названия чата Сёмы с собеседником WeChat.
const WeChatChatPrefix = "WeChat · "

// wechatChatOp — начало номера операции у отправки, которую человек сделал
// из чата Сёмы: такая реплика уже стоит в ленте, и перенос её пропускает.
const wechatChatOp = "chat:"

// wechatMirrorBatch — сколько сообщений одного собеседника переносится за
// проход: остальное догонит следующий.
const wechatMirrorBatch = 200

// WeChatChatName — имя собеседника для человека.
func WeChatChatName(c store.WeChatChat) string {
	if c.Peer == "filehelper" {
		return "Передача файлов"
	}
	if c.Title != "" {
		return c.Title
	}
	return c.Peer
}

// wechatChatFor — чат Сёмы для переписки с собеседником; заводится при
// первом обращении, история — последние tg.history сообщений, уже
// сохранённых Сёмой.
func (e *Engine) wechatChatFor(ctx context.Context, account string, c store.WeChatChat) (int64, error) {
	id, _, ok, err := e.store.WeChatChatLink(ctx, account, c.Peer)
	if err != nil {
		return 0, err
	}
	if ok {
		if _, err := e.store.Chat(id); err == nil {
			return id, nil
		}
	}
	start, err := e.store.WeChatHistoryStart(ctx, account, c.Peer, e.TGHistoryLimit())
	if err != nil {
		return 0, err
	}
	id, err = e.store.CreateChat(WeChatChatPrefix + WeChatChatName(c))
	if err != nil {
		return 0, err
	}
	if err := e.store.LinkWeChatChat(ctx, account, c.Peer, id, start); err != nil {
		return 0, err
	}
	log.Printf("wechat: завёл чат «%s» для переписки", WeChatChatName(c))
	return id, nil
}

// wechatMirrorPass — перенести новые сообщения в чаты Сёмы. Ошибка одного
// собеседника не останавливает остальных.
func (e *Engine) wechatMirrorPass(ctx context.Context, account string) error {
	chats, err := e.store.WeChatChats(ctx, account, "")
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range chats {
		if !c.Collect || c.Blocked {
			continue
		}
		if err := e.wechatMirrorChat(ctx, account, c); err != nil {
			errs = append(errs, fmt.Errorf("«%s»: %w", WeChatChatName(c), err))
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) wechatMirrorChat(ctx context.Context, account string, c store.WeChatChat) error {
	chatID, err := e.wechatChatFor(ctx, account, c)
	if err != nil {
		return err
	}
	_, mirrored, _, err := e.store.WeChatChatLink(ctx, account, c.Peer)
	if err != nil {
		return err
	}
	msgs, err := e.store.WeChatMessagesAfter(ctx, account, c.Peer, mirrored, wechatMirrorBatch)
	if err != nil || len(msgs) == 0 {
		return err
	}
	last := mirrored
	for _, m := range msgs {
		role, author, text, err := e.wechatLine(ctx, account, c, m)
		if err != nil {
			break
		}
		if text != "" {
			if err := e.store.AddChatMsgExt(chatID, role, author, text, m.At, "wechat:"+m.MessageID); err != nil {
				break
			}
		}
		last = m.ID
	}
	return e.store.SetWeChatMirrored(ctx, account, c.Peer, last)
}

// wechatSenderPrefix — в группе WeChat кладёт автора первой строкой
// содержимого: «wxid_abc:\nтекст».
var wechatSenderPrefix = regexp.MustCompile(`^([A-Za-z0-9_@.\-]{1,64}):\n`)

// wechatLine — как сообщение WeChat выглядит в ленте: роль, автор, текст.
// Пустой текст — в ленту не идёт.
func (e *Engine) wechatLine(ctx context.Context, account string, c store.WeChatChat, m store.WeChatStored) (role, author, text string, err error) {
	text = wechatKindText(m.Kind, m.Text)
	if m.Outgoing {
		op, bySema, err := e.store.WeChatSentFrom(ctx, account, strings.TrimPrefix(m.MessageID, "server:"))
		if err != nil {
			return "", "", "", err
		}
		switch {
		case bySema && strings.HasPrefix(op, wechatChatOp):
			return "", "", "", nil // человек написал из чата Сёмы — реплика уже в ленте
		case bySema && op != "":
			return "sent", "", text, nil // Сёма ответил сам: автоответ, модуль
		}
		return "user", "", text, nil // с телефона или с экрана настроек
	}
	if strings.HasSuffix(c.Peer, "@chatroom") {
		if p := wechatSenderPrefix.FindStringSubmatch(text); p != nil {
			text = strings.TrimPrefix(text, p[0])
			author = e.store.WeChatContactTitle(ctx, account, p[1])
			if author == "" {
				author = p[1]
			}
		}
	}
	return "peer", author, text, nil
}

// wechatKindText — текст сообщения по его виду. У картинок, голосовых и
// файлов вместо содержимого — короткая пометка: само содержимое лежит в
// хранилище WeChat, а в ленте нужно знать, что оно было.
func wechatKindText(kind int32, body string) string {
	switch kind {
	case 1:
		return strings.TrimSpace(body)
	case 3:
		return "[картинка]"
	case 34:
		return "[голосовое сообщение]"
	case 43:
		return "[видео]"
	case 47:
		return "[стикер]"
	case 48:
		return "[место на карте]"
	case 49:
		return "[файл или ссылка]"
	case 10000, 10002:
		return "" // служебные строки WeChat («вошёл в группу») ленту не засоряют
	}
	return "[сообщение WeChat]"
}

// MessengerName — название разговора без приставки мессенджера: «Telegram · »,
// «MAX · » и «WeChat · » называет группа, в которой разговор стоит.
func MessengerName(title string) string {
	for _, p := range []string{"Telegram · ", "MAX · ", WeChatChatPrefix} {
		if rest, ok := strings.CutPrefix(title, p); ok {
			return rest
		}
	}
	return title
}

// WeChatPeerOfChat — собеседник WeChat, к которому привязан чат Сёмы.
// Привязка к другому аккаунту WeChat (вошли заново под другим) не годится:
// писать от его имени нельзя.
func (e *Engine) WeChatPeerOfChat(chatID int64) (store.WeChatChat, bool) {
	account, peer, ok := e.store.WeChatPeerOfChat(chatID)
	if !ok {
		return store.WeChatChat{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := e.store.WeChatChat(ctx, account, peer)
	if err != nil {
		return store.WeChatChat{Account: account, Peer: peer}, true
	}
	return c, true
}

// WeChatChatIDs — чаты Сёмы собеседников, уже заведённые.
func (e *Engine) WeChatChatIDs(ctx context.Context) (map[string]int64, error) {
	account, err := e.wechatIdentity()
	if err != nil {
		return nil, err
	}
	return e.store.WeChatLinkedChats(ctx, account)
}

// wechatOpenChat — завести чат сразу, как только человек включил «Читать»:
// пункт в меню появляется без ожидания следующего прохода сбора.
func (e *Engine) wechatOpenChat(ctx context.Context, account, peer string) {
	c, err := e.store.WeChatChat(ctx, account, peer)
	if err != nil || !c.Collect || c.Blocked {
		return
	}
	if err := e.wechatMirrorChat(ctx, account, c); err != nil {
		log.Printf("wechat: чат «%s» не заведён: %v", WeChatChatName(c), err)
	}
}

// wechatOp — номер операции отправки из чата Сёмы.
func wechatOp(semaChat int64) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return wechatChatOp + strconv.FormatInt(semaChat, 10) + ":" + hex.EncodeToString(b[:])
}

// wechatSendByHuman — человек написал в чат собеседника: сообщение уходит
// сразу, без модели. Отправку разрешает «Писать первым» у чата — другого
// выключателя отправки у WeChat нет.
func (e *Engine) wechatSendByHuman(semaChat int64, c store.WeChatChat, text string) error {
	if err := e.wechatSendable(c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := e.wechatSendText(ctx, c.Peer, text, wechatOp(semaChat)); err != nil {
		return wechatSendError(c, err)
	}
	log.Printf("wechat: человек написал в «%s» (%d знаков)", WeChatChatName(c), len([]rune(text)))
	return e.store.AddChatMsg(semaChat, "user", text)
}

// wechatSendFileByHuman — файл, прикреплённый в чате собеседника, уходит ему.
func (e *Engine) wechatSendFileByHuman(semaChat int64, c store.WeChatChat, a *store.Attachment) error {
	if err := e.wechatSendable(c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	image := strings.HasPrefix(a.MIME, "image/jpeg")
	if err := e.wechatSendFile(ctx, c.Peer, a.ID, image, wechatOp(semaChat)); err != nil {
		return wechatSendError(c, err)
	}
	log.Printf("wechat: файл «%s» ушёл в «%s»", a.Filename, WeChatChatName(c))
	return e.store.AddChatMsg(semaChat, "user", fmt.Sprintf("Отправил файл «%s» (#%d)", a.Filename, a.ID))
}

func (e *Engine) wechatSendable(c store.WeChatChat) error {
	if c.Blocked {
		return fmt.Errorf("чат «%s» заблокирован: Сёма его не трогает", WeChatChatName(c))
	}
	account, err := e.wechatIdentity()
	if err != nil {
		return fmt.Errorf("WeChat не подключён: войдите в «Настройки → WeChat»")
	}
	if account != c.Account {
		return fmt.Errorf("чат «%s» заведён для другого аккаунта WeChat — писать от его имени нельзя", WeChatChatName(c))
	}
	return nil
}

func wechatSendError(c store.WeChatChat, err error) error {
	if errors.Is(err, store.ErrWeChatSendDenied) {
		return fmt.Errorf("в «%s» Сёма не пишет: включите «Писать первым» в настройках чата", WeChatChatName(c))
	}
	return err
}

// wechatClosedNote — пояснение в ветке переписки WeChat вместо текста.
const wechatClosedNote = "Текст переписки WeChat получает только доверенная модель на этой машине."

// wechatModelFits — можно ли модели переписку WeChat: доверенная и на этой
// машине, как у автоответов (askWeChatTrusted). Запасная модель роли
// считается тоже: отказ основной увёл бы тот же промпт ей.
func (e *Engine) wechatModelFits(model string) bool {
	fits := func(name string) bool { return e.ModelIsTrusted(name) && !e.ModelIsRemote(name) }
	if !fits(model) {
		return false
	}
	r := e.Role(RoleChat)
	return r.Spare == "" || r.Spare == roleNoneName || fits(r.Spare)
}
