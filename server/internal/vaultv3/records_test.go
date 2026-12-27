package vaultv3

import (
	"bytes"
	"testing"
	"time"
)

const exampleURI = "otpauth://totp/demo?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&digits=8"

func TestRecords(t *testing.T) {
	records := []Record{{"pw", Password, 1, []byte("synthetic")}, {"note", Note, 1, []byte("заметка")}, {"f", File, 1, []byte{0, 255}}, {"otp", Authenticator, 1, []byte(exampleURI)}, {"r", RecoveryCode, 1, []byte("test-code")}}
	data, e := Pack(records)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := unpack(data)
	if e != nil || len(rows) != len(records) {
		t.Fatal("decode")
	}
	for _, r := range records {
		if !bytes.Equal(rows[r.ID].Value, r.Value) {
			t.Fatal("value")
		}
	}
	code, e := currentCode(rows["otp"].Value, time.Unix(59, 0))
	if e != nil || string(code) != "94287082" {
		t.Fatal("RFC 6238")
	}
	for _, bad := range []string{exampleURI + "&secret=foo", exampleURI + "&algorithm=unknown", "otpauth://hotp/test", "https://example.test/"} {
		if _, _, e := parseOTP([]byte(bad)); e == nil {
			t.Fatal("bad OTP")
		}
	}
	if _, e := Pack(append(records, records[0])); e == nil {
		t.Fatal("duplicate")
	}
	if _, e := unpack(data[:len(data)-1]); e == nil {
		t.Fatal("truncated")
	}
}

type fakeGate struct {
	rights                          Rights
	checks, confirms, sends, audits int
	revoke, cancel, fail, success   bool
	value                           []byte
	lock                            func()
}

func (g *fakeGate) Check(p Prompt) Rights {
	g.checks++
	if g.revoke && g.checks > 1 {
		return Rights{}
	}
	return g.rights
}
func (g *fakeGate) Confirm(p Prompt) bool {
	g.confirms++
	if g.lock != nil {
		g.lock()
	}
	return !g.cancel
}
func (g *fakeGate) Deliver(p Prompt, data []byte) bool {
	g.sends++
	g.value = data
	return !g.fail && bytes.Equal(data, []byte("synthetic"))
}
func (g *fakeGate) Audit(a Action, ok bool) { g.audits++; g.success = ok }
func TestGate(t *testing.T) {
	data, _ := Pack([]Record{{"pw", Password, 1, []byte("synthetic")}, {"r", RecoveryCode, 1, []byte("test-code")}})
	p := []byte("fixture")
	blob, a, k, e := Create("s", p, data)
	clear(k)
	if e != nil {
		t.Fatal(e)
	}
	s, e := Unlock("s", a, blob, p, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Lock()
	for _, tc := range []string{"module", "no-sudo", "ssh-denied", "cancel", "revoked", "view", "recovery", "unknown", "failure", "ok", "lock"} {
		t.Run(tc, func(t *testing.T) {
			g := &fakeGate{rights: Rights{LocalOwner: true, SSH: true, Use: true}}
			b, _ := NewBroker(s, "owner", g)
			req := Request{RestartService, "host", "pw"}
			switch tc {
			case "module":
				g.rights.LocalOwner = false
			case "no-sudo":
				g.rights.NoSudo = true
			case "ssh-denied":
				g.rights.SSH = false
			case "cancel":
				g.cancel = true
			case "revoked":
				g.revoke = true
			case "view":
				req = Request{View, "desk", "pw"}
			case "recovery":
				req = Request{View, "desk", "r"}
				g.rights.View = true
			case "unknown":
				req.Action = "shell"
			case "failure":
				g.fail = true
			case "lock":
				g.lock = s.Lock
			}
			e := b.Run(req)
			if (e == nil) != (tc == "ok") || g.success != (tc == "ok") {
				t.Fatal("result")
			}
			if tc == "ok" || tc == "failure" {
				if g.sends != 1 || g.checks != 2 || g.confirms != 1 || g.audits != 1 || !bytes.Equal(g.value, make([]byte, 9)) {
					t.Fatal("handoff")
				}
			} else if g.sends != 0 {
				t.Fatal("delivered")
			}
			if (tc == "module" || tc == "no-sudo" || tc == "ssh-denied" || tc == "view") && g.confirms != 0 {
				t.Fatal("prompted")
			}
		})
	}
}
