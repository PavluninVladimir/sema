package mail

import (
	"strings"
	"testing"
)

func TestDeskLetterScreenCSS(t *testing.T) {
	raw := `<style>.column{width:50%;vertical-align:top}
 @media only screen and (max-width: 620px) { td.column, .outer .column{display:block !important; width:100% !important} }
 </style><table class="outer"><tr><td class="ignore column">A</td><td class="column">B</td></tr></table>`
	got := DisplayPictures(raw, nil)
	for _, want := range []string{`class="desk-column"`, `.desk-column{width:50%;vertical-align:top;}`, `@media (max-width:620px){td.desk-column,.desk-outer .desk-column{display:block!important;width:100%!important;}`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if plain := DisplayHTML(raw); strings.Contains(plain, "style") || strings.Contains(plain, "class") || strings.Contains(got, "ignore") {
		t.Fatal(plain, got)
	}
}
func TestDeskLetterScreenCSSIsolation(t *testing.T) {
	raw := `<style>@import "https://bad.example"; @font-face {src:url(https://bad.example)} @supports (display:grid){.x{width:21%}}
 @media print {.x{width:22%}} .x:has(a),[href]{color:red} .x{position:fixed;left:1px;width:calc(10px);color:navy; background:url(https://bad.example); font-family:"</style><script>doBad()</script><style>.x{z-index:11;--danger:red; height:200vh}</style><style media="print">.x{margin:11px}</style>
 <div class="x evil" onclick="doBad()">OK</div>`
	got := DisplayPictures(raw, nil)
	if !strings.Contains(got, "color:navy") || !strings.Contains(got, ">OK</div>") {
		t.Fatal(got)
	}
	for _, bad := range []string{"script", "doBad", "onclick", "evil", "http", "url(", "position", "calc", "z-index", "21%", "22%", "print", "11px", "red", "[href]", "has(", "@import", "@font-face", "danger", "200vh"} {
		if strings.Contains(got, bad) {
			t.Fatalf("unsafe %q in %s", bad, got)
		}
	}
	if got := DisplayPictures("<style>"+strings.Repeat(".x{color:navy}", 6000)+"</style><p class=x>OK</p>", nil); got != "<p>OK</p>" {
		t.Fatalf("oversized sheet: %d bytes", len(got))
	}
}
