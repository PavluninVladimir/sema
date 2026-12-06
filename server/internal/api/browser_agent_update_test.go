package api

import (
	"encoding/json"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

// «Обновление» агента в настоящем Chrome: одна заливка «Обновить до 1.0.5»,
// нажатие доходит до движка (живого провода в тесте нет — движок отвечает
// «не на связи», и это видно человеку), режим «сам» сохраняется нижней
// полосой.
func TestBrowserAgentUpdate(t *testing.T) {
	serversBrowserOnly(t)
	fx, srv := saServer(t)
	st := fx.St
	if err := st.SetAgentVersion("мак", "1.0.3"); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(engine.AgentUpdateInfo{Version: "1.0.3", Latest: "1.0.5", Newer: true, Via: "request"})
	if err := st.SetAgentUpdateInfo("мак", string(b)); err != nil {
		t.Fatal(err)
	}
	screen := entityAddr(agentsScreen, "мак", "")
	ctx := serversDesktop(t, srv.URL, screen)
	waitScreen(t, ctx, screen)
	saPoll(t, ctx, "раздел «Обновление» с одной заливкой", `(() => {
		const sec = document.getElementById('sec-agent-update');
		if (!sec) return false;
		const filled = sec.querySelectorAll('.row button.primary, .row .button.primary');
		return filled.length === 1 && filled[0].textContent.includes('Обновить до 1.0.5');
	})()`)
	karkasShot(t, ctx, "a7-agent-update")

	saClick(t, ctx, `#sec-agent-update .row button.primary, #sec-agent-update .row .button.primary`)
	saPoll(t, ctx, "нажатие дошло до движка", `document.getElementById('feed').textContent.includes('сейчас не на связи')`)

	saClick(t, ctx, `#sec-agent-update .field-segments label.segment:not(.selected)`)
	saPoll(t, ctx, "полоса сохранения появилась", `(() => { const bar = document.getElementById('save-bar'); return !!bar && !bar.hidden; })()`)
	saSave(t, ctx)
	if a, _ := st.Agent("мак"); engine.AgentUpdateMode(a) != engine.AgentUpdateAuto {
		t.Fatalf("режим «сам» не сохранился: %q", a.UpdateMode)
	}
	saPoll(t, ctx, "после сохранения выбрано «сам»", `(() => { const l = document.querySelector('#sec-agent-update .field-segments label.segment.selected'); return !!l && l.textContent.trim() === 'сам'; })()`)
}
