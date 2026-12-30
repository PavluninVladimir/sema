package store

import "strings"

// Ссылка ведёт только на однозначный заголовок или псевдоним в своём проекте.
func wikiReferences(body string) []string {
	var refs []string
	var fence string
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trim, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			fence = trim[:3]
			continue
		}
		for i, plain := range strings.Split(line, "`") {
			if i%2 == 1 {
				continue
			}
			for {
				before, rest, found := strings.Cut(plain, "[[")
				if !found {
					break
				}
				target, after, ok := strings.Cut(rest, "]]")
				if !ok {
					break
				}
				plain = after
				if strings.HasSuffix(before, "\\") {
					continue
				}
				name, _, _ := strings.Cut(target, "|")
				name, _, _ = strings.Cut(name, "#")
				if name != "" {
					refs = append(refs, name)
				}
			}
		}
	}
	return refs
}

// Дерево владельца содержит свойства для поиска, но не тексты остальных страниц.
func (s *Store) WikiTree(current WikiPage) ([]WikiPage, []string, error) {
	rows, err := s.db.Query("SELECT id,project,title,version,updated,parent,favorite,body," + wikiCreated + " FROM wiki_pages ORDER BY updated DESC,rowid DESC")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var pages []WikiPage
	var refs []string
	names := map[string]string{}
	links := map[string][]string{}
	for rows.Next() {
		var p WikiPage
		if err := rows.Scan(&p.ID, &p.Project, &p.Title, &p.Version, &p.Updated, &p.Parent, &p.Favorite, &p.Body, &p.Created); err != nil {
			return nil, nil, err
		}
		p.PropertyTypes = map[string]string{}
		p.Properties = wikiIndex(p.Body, p.PropertyTypes)
		if current.Version > 0 && p.Project == current.Project {
			for _, key := range append([]string{p.Title}, p.Properties["aliases"]...) {
				if old, ok := names[key]; ok && old != p.ID {
					names[key] = ""
				} else {
					names[key] = p.ID
				}
			}
			if p.ID != current.ID && strings.Contains(p.Body, "[[") {
				links[p.ID] = wikiReferences(p.Body)
			}
		}
		p.Body = ""
		pages = append(pages, p)
	}
	for _, p := range pages {
		for _, target := range links[p.ID] {
			if names[target] == current.ID {
				refs = append(refs, p.ID)
				break
			}
		}
	}
	return pages, refs, rows.Err()
}
