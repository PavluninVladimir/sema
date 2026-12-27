package mail

import (
	"regexp"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	xhtml "golang.org/x/net/html"
)

// Keep a bounded, reconstructed subset of newsletter CSS. Never insert an
// author's stylesheet, selector, class attribute or media query verbatim.
const maxLetterCSS = 64 << 10

var (
	letterMedia    = regexp.MustCompile(`^(?:(?:only )?screen *and *)?\( *(min|max)-width *: *([0-9]{1,4})px *\)$`)
	letterSelector = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9]{0,20})?(?:\.[a-zA-Z_-][a-zA-Z0-9_-]{0,63}){0,3}$`)
)

type letterSheet struct {
	classes map[string]bool
	rules   strings.Builder
}

func (s *letterSheet) attribute(n *xhtml.Node) string {
	if len(s.classes) == 0 {
		return ""
	}
	for _, a := range n.Attr {
		if a.Namespace != "" || a.Key != "class" || len(a.Val) > 2048 {
			continue
		}
		var names []string
		for _, c := range strings.Fields(a.Val) {
			if s.classes[c] && len(names) < 16 {
				names = append(names, "desk-"+c)
			}
		}
		if len(names) > 0 {
			return ` class="` + strings.Join(names, " ") + `"`
		}
	}
	return ""
}

func (s *letterSheet) selectors(value string) string {
	if len(value) > 512 {
		return ""
	}
	var allowed []string
	for _, group := range strings.Split(value, ",") {
		fields := strings.Fields(group)
		if len(fields) == 0 || len(fields) > 4 || !strings.Contains(group, ".") {
			continue
		}
		valid := true
		for _, part := range fields {
			if !letterSelector.MatchString(part) {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		for _, part := range fields {
			for _, name := range strings.Split(part, ".")[1:] {
				s.classes[name] = true
			}
		}
		allowed = append(allowed, strings.ReplaceAll(strings.Join(fields, " "), ".", ".desk-"))
	}
	return strings.Join(allowed, ",")
}

func letterTokens(p *css.Parser) string {
	var b strings.Builder
	for _, v := range p.Values() {
		if b.Len()+len(v.Data) > 1024 {
			return ""
		}
		b.Write(v.Data)
	}
	return strings.TrimSpace(b.String())
}

func (s *letterSheet) parse(text string) {
	p := css.NewParser(parse.NewInputString(text), false)
	var declarations strings.Builder
	var selector, media string
	var skipped int
	for {
		grammar, _, name := p.Next()
		if grammar == css.ErrorGrammar || s.rules.Len() >= maxLetterCSS {
			return
		}
		switch grammar {
		case css.BeginAtRuleGrammar:
			if skipped == 0 && selector == "" && media == "" && strings.EqualFold(string(name), "@media") {
				if m := letterMedia.FindStringSubmatch(strings.ToLower(letterTokens(p))); m != nil {
					media = "@media (" + m[1] + "-width:" + m[2] + "px)"
					continue
				}
			}
			skipped++
		case css.BeginRulesetGrammar:
			if skipped == 0 && selector == "" {
				selector = s.selectors(letterTokens(p))
				if selector != "" {
					continue
				}
			}
			skipped++
		case css.EndAtRuleGrammar, css.EndRulesetGrammar:
			if skipped > 0 {
				skipped--
				continue
			}
			if grammar == css.EndAtRuleGrammar {
				media = ""
				continue
			}
			if selector != "" && declarations.Len() > 0 {
				rule := selector + "{" + declarations.String() + "}"
				if media != "" {
					rule = media + "{" + rule + "}"
				}
				if s.rules.Len()+len(rule) > maxLetterCSS {
					return
				}
				s.rules.WriteString(rule)
			}
			selector = ""
			declarations.Reset()
		case css.DeclarationGrammar:
			if skipped != 0 || selector == "" || declarations.Len() > 2048 {
				continue
			}
			k := strings.ToLower(string(name))
			v := strings.ToLower(letterTokens(p))
			important := ""
			if bare, ok := strings.CutSuffix(v, "!important"); ok {
				v = strings.TrimSpace(bare)
				important = "!important"
			}
			if k == "background" {
				k = "background-color"
			}
			if safe := letterStyle(k, v); safe != "" {
				if k == "width" && !strings.HasSuffix(safe, "%") {
					safe = "min(" + safe + ",100%)"
				}
				declarations.WriteString(k + ":" + safe + important + ";")
			}
		}
	}
}

func (s *letterSheet) collect(root *xhtml.Node) {
	s.classes = make(map[string]bool)
	budget := maxLetterCSS
	for n := range root.Descendants() {
		if n.Type != xhtml.ElementNode || n.Data != "style" || n.Namespace != "" || n.FirstChild == nil || n.FirstChild.Type != xhtml.TextNode {
			continue
		}
		text := n.FirstChild.Data
		if len(text) > budget {
			continue
		}
		permitted := true
		for _, a := range n.Attr {
			v := strings.ToLower(strings.TrimSpace(a.Val))
			if (a.Key == "media" && v != "" && v != "all" && v != "screen") || (a.Key == "type" && v != "" && v != "text/css") {
				permitted = false
			}
		}
		if permitted {
			budget -= len(text)
			s.parse(text)
		}
	}
}
