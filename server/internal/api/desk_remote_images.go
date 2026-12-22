package api

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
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
			bar.Text = fmt.Sprintf("Загружено %d из %d. Остальные недоступны или превышают лимит.", len(o.images), len(o.urls))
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
		images := fetchDeskImages(client, row.urls, row.images, row.limit)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.items[token] == row {
			row.loading = false
			row.attempted = true
			row.images = images
		}
	}()
	return nil
}
func fetchDeskImages(client *http.Client, urls []string, previous map[string]string, limit int) map[string]string {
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
	var wg sync.WaitGroup
	for range min(3, len(urls)) {
		wg.Go(func() {
			for addr := range jobs {
				if ctx.Err() != nil {
					return
				}
				data := deskImageGet(ctx, client, addr)
				if len(data) == 0 {
					continue
				}
				uri := mail.InlinePictureFit(data, limit)
				mu.Lock()
				if uri != "" && len(uri) <= left {
					pics["remote:"+addr] = uri
					left -= len(uri)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return pics
}
func deskImageGet(ctx context.Context, client *http.Client, addr string) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil || netguard.ValidateURL(req.URL) != nil {
		return nil
	}
	req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/gif")
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > mail.MaxPictureBytes {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, mail.MaxPictureBytes+1))
	if err != nil || len(b) > mail.MaxPictureBytes {
		return nil
	}
	return b
}

func (s *Server) deskLetterContent(doc *Document, screen string, msg mail.FolderMessage, snippet, empty string, loading bool) {
	bar, pictures := s.deskData.images.offer(screen, msg.Body.HTML, msg.Pictures)
	if msg.SecurityNote != "" {
		doc.Components = append(doc.Components, Component{Type: "text", Text: msg.SecurityNote})
	}
	if bar.Type != "" {
		doc.Components = append(doc.Components, bar)
	}
	body := s.deskData.rendered.body(screen, msg.Body.Text, msg.Body.HTML, snippet, empty, pictures)
	if loading {
		body.Meta = "mail-images-loading"
		if body.Text == empty {
			body.Text = "Загружаю письмо…"
		}
	}
	doc.Components = append(doc.Components, body)
}
