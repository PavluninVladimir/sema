package api

import (
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"strconv"
	"strings"
)

func deskBody(plain, rich, snippet, empty string) Component {
	return deskPictureBody(plain, rich, snippet, empty, nil)
}
func deskPictureBody(plain, rich, snippet, empty string, pictures map[string]string) Component {
	if html := mail.DisplayPictures(rich, pictures); html != "" {
		return Component{Type: "text", Style: "mail-html", Text: html}
	}
	body := mail.DisplayText(plain)
	if strings.TrimSpace(body) == "" {
		body = mail.CleanSnippet(mail.DisplayText(snippet))
	}
	if strings.TrimSpace(body) == "" {
		body = empty
	}
	return Component{Type: "text", Style: "mail-body", Text: body}
}

// Link only messages with shared identifiers in the same mailbox. References
// may point to a parent outside the current page. Never group by subject.
func deskThreads(page []*store.Message) []string {
	type key struct{ box, id string }
	first := map[key]int{}
	parent := make([]int, len(page))
	root := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for i, m := range page {
		parent[i] = i
		for _, ref := range append(strings.Fields(m.Refs), m.MessageID, m.InReplyTo) {
			ref = strings.Trim(strings.TrimSpace(ref), "<>")
			if ref == "" || strings.ContainsAny(ref, " \t\r\n<>") {
				continue
			}
			k := key{m.Account, ref}
			if j, ok := first[k]; ok {
				a, b := root(i), root(j)
				parent[max(a, b)] = min(a, b)
			} else {
				first[k] = i
			}
		}
	}
	counts := map[int]int{}
	for i := range page {
		counts[root(i)]++
	}
	out := make([]string, len(page))
	for i := range page {
		if j := root(i); counts[j] > 1 {
			out[i] = strconv.FormatInt(page[j].ID, 10)
		}
	}
	return out
}
