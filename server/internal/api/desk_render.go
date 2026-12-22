package api

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"hash"
	"sort"
	"strconv"
	"sync"
)

// Per-profile cache of the final safe fragment. Polls and returning to a
// letter do not reparse HTML or decode embedded images. All inputs,
// including the current set of allowed images, participate in the key.
type letterRenderCache struct {
	mu       sync.Mutex
	items    []renderedLetter
	pictures []renderedLetter
}
type renderedLetter struct {
	key  [32]byte
	html string
}

func hashField(h hash.Hash, value string) {
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(value)))
	h.Write(n[:])
	// Bound temporary memory even for a data URI.
	var b [4096]byte
	for len(value) > 0 {
		size := copy(b[:], value)
		h.Write(b[:size])
		value = value[size:]
	}
}
func (c *letterRenderCache) body(screen, plain, rich, snippet, empty string, pictures map[string]string) Component {
	if rich == "" {
		return deskPictureBody(plain, rich, snippet, empty, pictures)
	}
	h := sha256.New()
	for _, s := range []string{screen, rich} {
		hashField(h, s)
	}
	keys := make([]string, 0, len(pictures))
	for k := range pictures {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		hashField(h, k)
		hashField(h, pictures[k])
	}
	var key [32]byte
	h.Sum(key[:0])
	c.mu.Lock()
	for _, it := range c.items {
		if it.key == key {
			c.mu.Unlock()
			return Component{Type: "text", Style: "mail-html", Text: it.html}
		}
	}
	c.mu.Unlock()
	body := deskPictureBody(plain, rich, snippet, empty, pictures)
	if body.Style == "mail-html" {
		c.mu.Lock()
		// Each fragment is limited to 2 MiB. Keep no more than six.
		if len(c.items) >= 6 {
			copy(c.items, c.items[1:])
			c.items = c.items[:5]
		}
		c.items = append(c.items, renderedLetter{key, body.Text})
		c.mu.Unlock()
	}
	return body
}

func imageOfferToken(screen, raw string) string {
	h := sha256.New()
	hashField(h, screen)
	hashField(h, raw)
	return hex.EncodeToString(h.Sum(nil))
}

// Hash the bytes after the file access check. Two attachments with the same
// name or CID do not necessarily contain the same picture.
func (c *letterRenderCache) picture(raw []byte) string { return c.pictureFit(raw, 1500<<10) }
func (c *letterRenderCache) pictureFit(raw []byte, limit int) string {
	if len(raw) == 0 || len(raw) > mail.MaxPictureBytes {
		return ""
	}
	h := sha256.New()
	hashField(h, strconv.Itoa(limit))
	h.Write(raw)
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	c.mu.Lock()
	for _, it := range c.pictures {
		if it.key == key {
			c.mu.Unlock()
			return it.html
		}
	}
	c.mu.Unlock()
	uri := mail.InlinePictureFit(raw, limit)
	if uri != "" {
		c.mu.Lock()
		if len(c.pictures) >= 12 {
			copy(c.pictures, c.pictures[1:])
			c.pictures = c.pictures[:11]
		}
		c.pictures = append(c.pictures, renderedLetter{key, uri})
		c.mu.Unlock()
	}
	return uri
}
