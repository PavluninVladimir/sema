package web

import (
	"regexp"
	"strings"
	"testing"
)

// Наведение — только там, где есть мышь (ux-audit-fixes 2.3): на телефоне
// :hover «залипает» после касания, и строка остаётся подсвеченной, пока не
// коснёшься другой. Каждое правило с :hover живёт внутри
// @media (hover: hover).
func TestHoverOnlyWhereThereIsAMouse(t *testing.T) {
	data, _ := files.ReadFile("static/style.css")
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), "")
	var stack []bool
	tok := regexp.MustCompile(`@media[^{]*\{|\{|\}|:hover`)
	for _, m := range tok.FindAllStringIndex(css, -1) {
		t0 := css[m[0]:m[1]]
		switch {
		case strings.HasPrefix(t0, "@media"):
			stack = append(stack, strings.Contains(t0, "hover: hover"))
		case t0 == "{":
			stack = append(stack, false)
		case t0 == "}":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			inside := false
			for _, h := range stack {
				inside = inside || h
			}
			if !inside {
				line := strings.Count(css[:m[0]], "\n") + 1
				t.Errorf("style.css: :hover вне @media (hover: hover), строка ~%d", line)
			}
		}
	}
}

// Переключатель двигает ручку transform, а не left (ux-audit-fixes 2.7).
func TestSwitchMovesByTransform(t *testing.T) {
	data, _ := files.ReadFile("static/style.css")
	for _, m := range regexp.MustCompile(`(?m)^[^{}]*(switch|field-toggle)[^{]*\{[^}]*\}`).FindAllString(string(data), -1) {
		if strings.Contains(m, "transition: left") || regexp.MustCompile(`::after \{[^}]*\bleft: (1[68]|20)px`).MatchString(m) {
			t.Errorf("переключатель ездит по left: %s", strings.TrimSpace(m))
		}
	}
}
