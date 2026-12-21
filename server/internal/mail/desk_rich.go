package mail

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"unicode/utf8"
)

// Offsets are UTF-8 bytes from the GPUI editor. The wire format cannot
// carry arbitrary HTML, CSS, remote images or header values.
type styleRun struct {
	Start int   `json:"start"`
	End   int   `json:"end"`
	Mask  uint8 `json:"mask"`
}
type draftStyle struct {
	Runs     []styleRun `json:"runs"`
	Size     int        `json:"size"`
	Face     int        `json:"face"`
	Priority int        `json:"priority"`
}

func DraftHTML(text, format string) (string, int, error) { return draftHTML(text, format, false) }
func draftHTML(text, format string, force bool) (string, int, error) {
	if format == "" && force {
		format = "{}"
	}
	if format == "" {
		return "", 0, nil
	}
	var f draftStyle
	invalid := fmt.Errorf("Не удалось прочитать оформление письма. Проверьте выделение и сохраните ещё раз.")
	if len(format) > 512<<10 || json.Unmarshal([]byte(format), &f) != nil || len(f.Runs) > 8192 || f.Face < 0 || f.Face > 2 || f.Priority < 0 || f.Priority > 2 || (f.Size != 0 && (f.Size < 9 || f.Size > 32)) || !utf8.ValidString(text) {
		return "", 0, invalid
	}
	end := 0
	for _, r := range f.Runs {
		if r.Start < end || r.End <= r.Start || r.End > len(text) || !utf8.RuneStart(text[r.Start]) || r.End < len(text) && !utf8.RuneStart(text[r.End]) || r.Mask == 0 || r.Mask > 127 {
			return "", 0, invalid
		}
		end = r.End
	}
	if !force && len(f.Runs) == 0 && f.Face == 0 && (f.Size == 0 || f.Size == 12) {
		return "", f.Priority, nil
	}
	if f.Size == 0 {
		f.Size = 12
	}
	var out strings.Builder
	font := []string{"Arial, sans-serif", "Georgia, serif", "Courier New, monospace"}[f.Face]
	fmt.Fprintf(&out, `<div style="font-family:%s;font-size:%dpt">`, font, f.Size)
	tags := [][2]string{{"<strong>", "</strong>"}, {"<em>", "</em>"}, {"<u>", "</u>"}, {"<s>", "</s>"}, {`<span style="color:#214fbd">`, "</span>"}, {`<span style="background-color:#fff2a8">`, "</span>"}}
	cursor := 0
	put := func(start, stop int) {
		for start < stop {
			for cursor < len(f.Runs) && f.Runs[cursor].End <= start {
				cursor++
			}
			cut, mask := stop, uint8(0)
			if cursor < len(f.Runs) {
				run := f.Runs[cursor]
				if start < run.Start {
					cut = min(cut, run.Start)
				} else {
					cut = min(cut, run.End)
					mask = run.Mask
				}
			}
			for i, t := range tags {
				if mask&(1<<i) != 0 {
					out.WriteString(t[0])
				}
			}
			out.WriteString(html.EscapeString(text[start:cut]))
			for i := len(tags) - 1; i >= 0; i-- {
				if mask&(1<<i) != 0 {
					out.WriteString(tags[i][1])
				}
			}
			start = cut
		}
	}
	offset, table := 0, false
	for line := range strings.SplitSeq(text, "\n") {
		for cursor < len(f.Runs) && f.Runs[cursor].End <= offset {
			cursor++
		}
		row := cursor < len(f.Runs) && f.Runs[cursor].Start <= offset && f.Runs[cursor].Mask&64 != 0 && strings.Contains(line, "\t")
		if table && !row {
			out.WriteString("</table>")
		}
		if row {
			if !table {
				out.WriteString(`<table border="1" cellpadding="5" cellspacing="0">`)
			}
			out.WriteString("<tr>")
			col := offset
			for cell := range strings.SplitSeq(line, "\t") {
				out.WriteString("<td>")
				put(col, col+len(cell))
				out.WriteString("</td>")
				col += len(cell) + 1
			}
			out.WriteString("</tr>")
		} else {
			put(offset, offset+len(line))
			if offset+len(line) < len(text) {
				out.WriteString("<br>")
			}
		}
		table = row
		offset += len(line) + 1
		if out.Len() > 8<<20 {
			return "", 0, invalid
		}
	}
	if table {
		out.WriteString("</table>")
	}
	out.WriteString("</div>")
	return out.String(), f.Priority, nil
}
