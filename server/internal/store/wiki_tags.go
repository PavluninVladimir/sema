package store

import (
	"regexp"
	"strings"
)

// Индекс владельца. Теги из текста не копируются в исходный YAML.
var wikiInlineTag = regexp.MustCompile(`(^|[[:space:](,;>])#([\p{L}\p{N}_/-]+)`)
var wikiNonText = regexp.MustCompile("`+[^`]*`+|\\[\\[[^]]*\\]\\]|\\]\\([^)]*\\)")

func wikiIndex(body string, types ...map[string]string) map[string][]string {
	props, start, err := wikiProperties(body, types...)
	if err != nil {
		return props
	}
	seen := map[string]bool{}
	var tags []string
	add := func(raw string) {
		tag := strings.TrimPrefix(strings.TrimSpace(raw), "#")
		key := strings.ToLower(tag)
		if key != "" && !seen[key] {
			seen[key] = true
			tags = append(tags, tag)
		}
	}
	for _, tag := range props["tags"] {
		add(tag)
	}
	fence := ""
	for line := range strings.SplitSeq(body[start:], "\n") {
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
		if !strings.Contains(line, "#") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		for _, match := range wikiInlineTag.FindAllStringSubmatch(wikiNonText.ReplaceAllString(line, " "), -1) {
			add(match[2])
		}
	}
	if len(tags) > 0 {
		if props == nil {
			props = map[string][]string{}
		}
		props["tags"] = tags
	}
	return props
}
