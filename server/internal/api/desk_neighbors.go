package api

import (
	"fmt"
	"slices"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
)

// Только при чтении письма. Открытие папки и синхронизация по-прежнему
// запрашивают заголовки. Соседи определяются по порядку в приложении на Mac, а не по UID.
func (c *deskMailCache) warmNeighbors(key deskMailKey, load func(deskMailKey) (deskMailValue, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	selected := c.items[key]
	if key.uid == 0 || c.warming >= 2 || selected == nil || time.Since(selected.neighborsChecked) < time.Minute {
		return
	}
	// Повторный опрос экрана и появление встроенных картинок не должны
	// запускать те же фоновые чтения при ошибке одного из соседей.
	selected.neighborsChecked = time.Now()
	var entries []mail.FolderEntry
	var newest time.Time
	for k, page := range c.items {
		if k.uid == 0 && k.source == key.source && k.folder == key.folder && page.value.validity == key.validity &&
			page.value.loaded.After(newest) && !page.value.stale && slices.ContainsFunc(page.value.entries, func(it mail.FolderEntry) bool { return it.UID == key.uid }) {
			entries, newest = page.value.entries, page.value.loaded
		}
	}
	if len(entries) < 2 {
		return
	}
	order := make([]int, len(entries))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return entries[j].Date.Compare(entries[i].Date) })
	index := slices.IndexFunc(order, func(i int) bool { return entries[i].UID == key.uid })
	if index < 0 {
		return
	}
	for _, delta := range []int{1, -1, 2} {
		if c.warming >= 2 {
			break
		}
		i := index + delta
		if i < 0 || i >= len(order) {
			continue
		}
		next := key
		next.uid = entries[order[i]].UID
		if next.uid == 0 || c.items[next] != nil {
			continue
		}
		if len(c.items) >= deskMailSlots {
			// Не вытесняем открытые письма и страницы ради предположения.
			var oldest *deskCachedMail
			var victim deskMailKey
			for k, row := range c.items {
				if k.uid != 0 && row.ready == nil && k != key && (oldest == nil || row.used.Before(oldest.used)) {
					oldest, victim = row, k
				}
			}
			if oldest == nil {
				return
			}
			c.remove(victim)
		}
		row := &deskCachedMail{used: time.Now(), ready: make(chan struct{})}
		c.items[next] = row
		c.warming++
		go func() {
			c.fetch(next, row, func() (deskMailValue, error) { return load(next) })
			c.mu.Lock()
			defer c.mu.Unlock()
			c.warming--
			if c.items[next] == row && row.err != nil {
				c.remove(next)
			}
		}()
	}
}

// Читаем с теми же проверками, что и при явном выборе. Внешние картинки
// и файлы по ссылкам предзагрузка не запрашивает.
func (s *Server) warmDeskLetter(k deskMailKey) (deskMailValue, error) {
	cfg := s.eng.DeskMailConfig(k.source.name)
	if cfg == nil || cfg.Skipped(k.folder) || deskMailboxKey(k.source.name, cfg) != k.source || s.deskData.mail.preview(k).UID != k.uid {
		return deskMailValue{}, fmt.Errorf("Папка изменилась")
	}
	v, err := s.loadDeskPage(k, nil)
	if err == nil && v.letter.ExchangeID != "" && len(v.letter.Parts) > 0 && v.letter.Pictures == nil {
		if ids, wanted := inlineFiles(v.letter); len(ids) > 0 {
			v.letter.Pictures, _ = s.inlinePictures(k, v.letter, ids, wanted)
		}
	}
	return v, err
}
