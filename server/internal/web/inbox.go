package web

import "strings"

// Inbox сохраняет фильтры сервера. Для просмотра берём только уже выданный
// фрагмент видимого письма, не открывая переписку и внешние изображения.
type inboxView struct {
	Groups, Other []Block
	First         *Block
}

func (s Screen) Inbox() *inboxView {
	if (s.Addr != "inbox" && !strings.HasPrefix(s.Addr, "inbox@")) || s.SearchQuery != "" {
		return nil
	}
	v := &inboxView{}
	for _, group := range s.Blocks {
		if group.Kind != "раздел" || !strings.HasPrefix(group.ID, "digest-") {
			v.Other = append(v.Other, group)
			continue
		}
		v.Groups = append(v.Groups, group)
		if group.Collapsed || v.First != nil {
			continue
		}
		for i := range group.Children {
			r := &group.Children[i]
			if r.Style == "mail-inbox-row" && strings.HasPrefix(r.GoTo, "msg:") {
				v.First = r
				break
			}
		}
	}
	if len(v.Groups) == 0 {
		return nil
	}
	return v
}
