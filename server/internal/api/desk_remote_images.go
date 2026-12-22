package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/netguard"
)

// The UI receives only the ID of an offer created from a specific letter.
// Rendering registers an offer, never a request. One click is not consent
// to refresh URLs on a timer or fetch resources in another message.
type deskImageOffers struct {
	mu     sync.Mutex
	items  map[string]*deskImageOffer
	client *http.Client
}
type deskImageOffer struct {
	screen             string
	used               time.Time
	urls               []string
	limit              int
	loading, attempted bool
	images             map[string]string
	reasons            string
}

func (c *deskImageOffers) offer(screen, html string, local map[string]string) (Component, map[string]string) {
	if html == "" || len(html) > 1<<20 {
		return Component{}, local
	}
	token := imageOfferToken(screen, html)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[string]*deskImageOffer)
	}
	now := time.Now()
	for id, row := range c.items {
		if now.Sub(row.used) > 10*time.Minute {
			delete(c.items, id)
		}
	}
	o := c.items[token]
	if o == nil {
		urls := mail.ExternalPictures(html)
		if len(c.items) >= 12 {
			var oldest string
			for id, row := range c.items {
				if !row.loading && (oldest == "" || row.used.Before(c.items[oldest].used)) {
					oldest = id
				}
			}
			if oldest == "" {
				return Component{}, local
			}
			delete(c.items, oldest)
		}
		o = &deskImageOffer{screen: screen, urls: urls, limit: mail.PictureLimit(html)}
		c.items[token] = o
	}
	o.used = now
	if len(o.urls) == 0 {
		return Component{}, local
	}
	pics := local
	if len(o.images) > 0 {
		pics = make(map[string]string, len(local)+len(o.images))
		maps.Copy(pics, local)
		maps.Copy(pics, o.images)
	}
	bar := Component{Type: "button", Style: "mail-images"}
	switch {
	case o.loading:
		bar.Text = "Загружаю изображения…"
		bar.Meta = "mail-images-loading"
	case len(o.images) == len(o.urls):
		return Component{}, pics
	default:
		bar.Actions = []Action{{Action: "desk_load_images", Target: token, Label: "Загрузить изображения"}}
		if o.attempted {
			bar.Text = fmt.Sprintf("Загружено %d из %d. %s", len(o.images), len(o.urls), o.reasons)
			bar.Actions[0].Label = "Повторить"
		}
	}
	return bar, pics
}

func (c *deskImageOffers) start(screen, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.items[token]
	if row == nil || row.screen != screen || time.Since(row.used) > 10*time.Minute {
		return fmt.Errorf("Откройте письмо заново")
	}
	if row.loading || len(row.images) == len(row.urls) {
		return nil
	}
	active := 0
	for _, other := range c.items {
		if other.loading {
			active++
		}
	}
	if active >= 3 {
		return fmt.Errorf("Дождитесь загрузки изображений")
	}
	if c.client == nil {
		c.client = netguard.Client(5 * time.Second)
		c.client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			r.Header.Del("Referer")
			return netguard.SameOriginRedirect(r, via)
		}
	}
	row.loading = true
	client := c.client
	go func() {
		images, reasons := fetchDeskImages(client, row.urls, row.images, row.limit)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.items[token] == row {
			row.loading = false
			row.attempted = true
			row.images, row.reasons = images, reasons
		}
	}()
	return nil
}
func fetchDeskImages(client *http.Client, urls []string, previous map[string]string, limit int) (map[string]string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	pics := map[string]string{}
	maps.Copy(pics, previous)
	left := 1500 << 10
	for _, p := range pics {
		left -= len(p)
	}
	jobs := make(chan string, len(urls))
	for _, u := range urls {
		if pics["remote:"+u] == "" {
			jobs <- u
		}
	}
	close(jobs)
	var mu sync.Mutex
	failures := map[string]int{}
	var wg sync.WaitGroup
	for range min(3, len(urls)) {
		wg.Go(func() {
			for addr := range jobs {
				data, reason := deskImageGet(ctx, client, addr)
				var uri string
				if reason == "" {
					uri, reason = mail.PrepareDeskPicture(data, limit)
				}
				mu.Lock()
				if reason == "" && len(uri) > left {
					reason = mail.PictureNoSpace
				}
				if reason != "" {
					failures[reason]++
				} else {
					pics["remote:"+addr] = uri
					left -= len(uri)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	var reasons []string
	for reason, count := range failures {
		if len(failures) > 1 && count > 1 {
			reason += fmt.Sprintf(" (×%d)", count)
		}
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	return pics, strings.Join(reasons, ". ")
}

func deskImageFailure(err error) string {
	var timeout net.Error
	var dns *net.DNSError
	switch {
	case errors.Is(err, netguard.ErrPrivateAddress):
		return "Загрузка из внутренней сети заблокирована"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "Истекло время ожидания"
	case errors.As(err, &dns):
		return "Не удалось найти сервер изображений"
	}
	return "Не удалось подключиться к серверу изображений"
}

func deskImageGet(ctx context.Context, client *http.Client, addr string) ([]byte, string) {
	if ctx.Err() != nil {
		return nil, deskImageFailure(ctx.Err())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil || netguard.ValidateURL(req.URL) != nil {
		return nil, "Адрес заблокирован правилами безопасности"
	}
	req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/gif")
	res, err := client.Do(req)
	if err != nil {
		if res != nil {
			return nil, "Перенаправление заблокировано"
		}
		return nil, deskImageFailure(err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case 401, 403:
		return nil, fmt.Sprintf("Сервер отказал в доступе (HTTP %d)", res.StatusCode)
	case 404, 410:
		return nil, fmt.Sprintf("Изображение не найдено (HTTP %d)", res.StatusCode)
	default:
		return nil, fmt.Sprintf("Сервер вернул HTTP %d", res.StatusCode)
	}
	if res.ContentLength > mail.MaxPictureBytes {
		return nil, mail.PictureTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, mail.MaxPictureBytes+1))
	if err != nil {
		return nil, deskImageFailure(err)
	}
	if len(b) > mail.MaxPictureBytes {
		return nil, mail.PictureTooLarge
	}
	return b, ""
}

func (s *Server) deskLetterContent(doc *Document, screen string, msg mail.FolderMessage, snippet, empty string, loading bool) {
	bar, pictures := s.deskData.images.offer(screen, msg.Body.HTML, msg.Pictures)
	if msg.SecurityNote != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: msg.SecurityNote})
	}
	if bar.Type != "" {
		doc.Components = append(doc.Components, bar)
	}
	var body Component
	if loading {
		html, stable := mail.DisplayPendingPictures(msg.Body.HTML, pictures)
		body = Component{Type: "text", Style: "mail-html", Text: html, Meta: "mail-images-loading"}
		if !stable || html == "" {
			body.Level = "inline-pending"
		}
	} else {
		body = s.deskData.rendered.body(screen, msg.Body.Text, msg.Body.HTML, snippet, empty, pictures)
	}
	doc.Components = append(doc.Components, body)
}
