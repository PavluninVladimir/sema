package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

func TestWorkspaceManagedDevice(t *testing.T) {
	c := sdRead(t)
	n := sdLocal(t, c, c.Spaces[0])
	var value string
	sdCheck(t, n.st.InitWorkspaceOwner(func(v string) error { value = v; return nil }))
	owner, _ := n.st.TokenByValue(value)
	me, err := n.st.WorkspaceSelf(owner)
	sdCheck(t, err)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	sdCheck(t, err)
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	raw, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, priv)
	sdCheck(t, err)
	path := filepath.Join(t.TempDir(), "devices.pem")
	sdCheck(t, os.WriteFile(path, []byte("not a certificate"), 0600))
	if _, err := workspaceDeviceTLS(path); err == nil {
		t.Fatal("неверный УЦ принят")
	}
	sdCheck(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0600))
	cfg, err := workspaceDeviceTLS(path)
	sdCheck(t, err)
	server := httptest.NewUnstartedServer(n.srv.Config.Handler)
	server.TLS = cfg
	server.StartTLS()
	defer server.Close()
	device := func(id int64) tls.Certificate {
		pk, sk, err := ed25519.GenerateKey(rand.Reader)
		sdCheck(t, err)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(id), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Minute * 10), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, leaf, ca, pk, priv)
		sdCheck(t, err)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: sk}
	}
	first, other := device(2), device(3)
	pin := fmt.Sprintf("%x", sha256.Sum256(first.Certificate[0]))
	grant := store.WorkspaceGrant{Account: "tester", Role: workspace.Member, DeviceCertificate: pin, Rules: []workspace.Rule{{File: n.FileID, Action: workspace.View, Effect: workspace.Allow}}}
	key, err := n.st.GrantWorkspace(owner, me.Workspace, grant)
	sdCheck(t, err)
	plain, _ := n.st.TokenByValue(key)
	if _, err := n.st.WorkspaceSelf(plain); err == nil {
		t.Fatal("достаточно одного ключа")
	}
	grant.DeviceCertificate = "bad"
	if _, err := n.st.GrantWorkspace(owner, me.Workspace, grant); err == nil {
		t.Fatal("неверная привязка принята")
	}
	file := wsRoot + me.Workspace + fmt.Sprintf("/files/%d", n.FileID)
	wsRequest(t, n.URL, key, "GET", file, "", 403)
	client := func(cert ...tls.Certificate) *http.Client {
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.Certificates = cert
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 5 * time.Second}
	}
	check := func(cl *http.Client, token, path string, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+path, nil)
		sdCheck(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Client-Cert-SHA256", pin)
		resp, err := cl.Do(req)
		sdCheck(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		sdCheck(t, err)
		if resp.StatusCode != want || want != 200 && strings.Contains(string(data), c.Spaces[0].Marker) {
			t.Fatalf("%s: получен %d, ожидался %d", path, resp.StatusCode, want)
		}
	}
	managed := client(first)
	check(client(), value, wsRoot+"self", 200)
	for _, path := range []string{wsRoot + "self", file} {
		check(client(), key, path, 403)
		check(client(other), key, path, 403)
		check(managed, key, path, 200)
	}
	sdCheck(t, n.st.RevokeWorkspace(owner, me.Workspace, grant.Account))
	// После отзыва запрос останавливается ещё на проверке токена.
	check(managed, key, file, 401)
	check(managed, key, wsRoot+"self", 401)
}
