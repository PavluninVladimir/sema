package api

// Кэш счётчиков меню (ux-audit-fixes 9.4).
//
// Меню собирается на каждом экране, и до 6 декабря 2026 каждый переход
// стоил 15 запросов к базе на маке и 21–53 на Pi: число писем на решение
// по всем ящикам и по каждому, уровень и счётчик уведомлений, список
// чатов, черновики Telegram, ящики, WeChat, нижняя полоса телефона. Между
// двумя переходами они почти никогда не меняются.
//
// Готовые значения живут здесь, пока не случилось одно из трёх:
//   - хранилище сказало, что изменились «Уведомления», «Почта» или чаты
//     (тот же сигнал, что идёт веб-клиенту по проводу, — `Engine.LiveGen`);
//   - человек нажал кнопку (`executeSigned`): действие могло поменять
//     ящики, полосу телефона, подключение WeChat — этих сигналов нет;
//   - прошло menuCacheTTL: то, что меняется мимо хранилища, догонит.
//
// Экраны чатов читают список заново и в кэш его не кладут: их сборщики
// работают с ним дальше, а прочтение разговора кэш после себя сбрасывает. Кэш включён у рабочего сервера
// (`liveServer`); проверки, собирающие экраны через `New`, видят базу как
// раньше — ровно так же устроен фоновый индекс настроек.

import (
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// menuCacheTTL — дольше этого готовые счётчики не живут даже без сигналов.
const menuCacheTTL = 20 * time.Second

// menuGroups — группы экранов, изменение которых меняет счётчики меню.
var menuGroups = []string{store.ScreenNotifications, store.ScreenInbox, store.ScreenChats, "chat"}

// menuBox — ящик в меню «Почты».
type menuBox struct {
	name, host string
	pending    int
}

// menuData — всё, что меню берёт из базы. Срезы и карты общие для всех
// запросов, пока данные в кэше: их не правят, а читают.
type menuData struct {
	pending                int // писем ждут решения, все ящики
	boxes                  []menuBox
	owner                  string
	notifyLvl, notifyCnt   string
	chats                  []*store.Chat
	chatsErr               error
	drafts                 map[int64]int
	wechat                 *Screen
	phoneTabs              []string
	archMissing, archTotal int
}

type menuCache struct {
	mu   sync.Mutex
	on   bool
	data *menuData
	gen  uint64
	at   time.Time
}

// readMenuData — счётчики меню из базы, без кэша.
func (s *Server) readMenuData() *menuData {
	st := s.eng.Store()
	md := &menuData{}
	if n, err := st.CountByStatus(store.StatusPending); err == nil {
		md.pending = n
	}
	accounts := s.eng.Accounts()
	for _, a := range accounts {
		b := menuBox{name: a.Name, host: s.eng.MailConf(a.Name).Host}
		if n, err := st.CountByStatusAccount(store.StatusPending, a.Name, nil); err == nil {
			b.pending = n
		}
		md.boxes = append(md.boxes, b)
	}
	if len(accounts) > 0 {
		md.owner = accounts[0].Username
	}
	md.notifyLvl, md.notifyCnt = s.notifyLevel(), s.notifyBadge()
	md.chats, md.chatsErr = st.Chats()
	md.drafts = st.TGDraftCounts()
	md.wechat = s.wechatMenu()
	md.phoneTabs = s.eng.PhoneTabs()
	md.archMissing, md.archTotal = s.eng.ArchiveProgress()
	return md
}

// menuDataFor — счётчики меню для экрана: из кэша, если он включён и цел.
// fresh — читать заново и в кэш не класть: экраны чатов отдают список
// своим сборщикам, и общим ему быть незачем.
func (s *Server) menuDataFor(fresh bool) *menuData {
	c := &s.menu
	c.mu.Lock()
	on := c.on
	if on && !fresh && c.data != nil && time.Since(c.at) < menuCacheTTL && c.gen == s.eng.LiveGen(menuGroups...) {
		md := c.data
		c.mu.Unlock()
		return md
	}
	c.mu.Unlock()
	// номер — до чтения: изменение во время чтения сбросит кэш следующему
	gen := s.eng.LiveGen(menuGroups...)
	md := s.readMenuData()
	if on && !fresh && md.chatsErr == nil {
		c.mu.Lock()
		c.data, c.gen, c.at = md, gen, time.Now()
		c.mu.Unlock()
	}
	return md
}

// dropMenu — счётчики меню устарели: человек что-то сделал или открыл чат.
func (s *Server) dropMenu() {
	s.menu.mu.Lock()
	s.menu.data = nil
	s.menu.mu.Unlock()
}
