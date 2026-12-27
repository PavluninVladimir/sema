package mail

import (
	"bytes"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"image"
	"image/jpeg"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func signedPictureMIME(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 50, 35)), nil); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("Content-Type: multipart/related; boundary=example\r\nMIME-Version: 1.0\r\n\r\n--example\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<h1>Расписание</h1><img src=\"cid:banner%%40example.org\"><script>danger()</script>\r\n--example\r\nContent-Type: image/jpeg\r\nContent-ID: <banner@example.org>\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n--example--\r\n", base64.StdEncoding.EncodeToString(b.Bytes()))
}

func TestDeskSMIME(t *testing.T) {
	// Use an independent CMS writer, without the login keychain or a real mailbox.
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("requires OpenSSL for interoperability test")
	}
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if out, err := exec.Command(bin, "req", "-newkey", "rsa:2048", "-nodes", "-x509", "-days", "1", "-subj", "/CN=fixture", "-keyout", key, "-out", cert).CombinedOutput(); err != nil {
		t.Fatalf("fixture certificate: %v %.150s", err, out)
	}
	sign := exec.Command(bin, "smime", "-sign", "-binary", "-nodetach", "-signer", cert, "-inkey", key, "-outform", "DER")
	sign.Stdin = strings.NewReader(signedPictureMIME(t))
	raw, err := sign.Output()
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	examples := map[string][]byte{
		"DER":    raw,
		"base64": []byte(encoded + "\r\n"),
		"PEM":    pem.EncodeToMemory(&pem.Block{Type: "PKCS7", Bytes: raw}),
		"MIME":   []byte("MIME-Version: 1.0\r\nContent-Type: application/x-pkcs7-mime; name=smime.p7m\r\nContent-Transfer-Encoding: base64\r\n\r\n" + encoded + "\r\n"),
	}
	// Some systems provide LibreSSL without streaming support.
	stream := exec.Command(bin, "smime", "-sign", "-binary", "-nodetach", "-stream", "-signer", cert, "-inkey", key, "-outform", "DER")
	stream.Stdin = strings.NewReader(signedPictureMIME(t))
	if data, err := stream.Output(); err == nil && bytes.HasPrefix(data, []byte{0x30, 0x80}) {
		examples["BER"] = data
	}
	for name, data := range examples {
		t.Run(name, func(t *testing.T) {
			msg := FolderMessage{FileNames: []string{"smime.p7m"}}
			msg.ReadSigned(data)
			shown := DisplayPictures(msg.Body.HTML, msg.Pictures)
			if !strings.Contains(shown, "Расписание") || !strings.Contains(shown, "data:image/png;base64,") || strings.Contains(shown, "danger") || len(msg.FileNames) != 1 || !strings.Contains(msg.SecurityNote, "не проверена") {
				t.Fatal("unexpected signed content", msg.SecurityNote, shown)
			}
		})
	}
}
func TestDeskSMIMESafeFallback(t *testing.T) {
	encrypted, _ := asn1.Marshal(struct {
		Type    asn1.ObjectIdentifier
		Content []byte `asn1:"explicit,tag:0"`
	}{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3}, []byte("sensitive")})
	for i, b := range [][]byte{encrypted, []byte("not CMS"), make([]byte, MaxSignedBytes+1)} {
		msg := FolderMessage{Body: RichBody{Text: "Существующий текст"}, FileNames: []string{"smime.p7m"}}
		msg.ReadSigned(b)
		if (i == 0) != strings.Contains(msg.SecurityNote, "зашифровано") || msg.Body.Text != "Существующий текст" || msg.Body.HTML != "" || len(msg.FileNames) != 1 {
			t.Fatal(i, msg.SecurityNote)
		}
	}
}
func TestDeskPictureSources(t *testing.T) {
	original := signedPictureMIME(t)
	data := strings.Split(strings.Split(original, "base64\r\n\r\n")[1], "\r")[0]
	html := `<img src="data:image/jpeg;base64,` + data + `"><img src="https://images.example/file"><img src="http://127.0.0.1/test"><img src="https://intranet.local/x"><img src="file:///private"><img src="data:image/svg+xml;base64,dGVzdA=="><img width="1" src="https://pixel.example/test">`
	if urls := ExternalPictures(SanitizeHTML(html)); len(urls) != 1 || urls[0] != "https://images.example/file" {
		t.Fatal(urls)
	}
	if out := DisplayPictures(html, nil); strings.Count(out, "<img") != 1 || !strings.Contains(out, "data:image/png;base64,") || strings.Contains(out, "http") {
		t.Fatal(out)
	}
}
func TestDeskSMIMEChunks(t *testing.T) {
	valid := []byte{0x24, 0x80, 4, 3, 'a', 0, 0, 4, 1, 'b', 0, 0}
	if !bytes.Equal(streamingEnvelope(valid), []byte{4, 4, 'a', 0, 0, 'b'}) {
		t.Fatal("chunk boundaries")
	}
	for _, bad := range [][]byte{valid[:len(valid)-1], append(bytes.Clone(valid), 1), {0x24, 0x80, 2, 1, 1, 0, 0}, {4, 0x80, 0, 0}, bytes.Repeat([]byte{0x30, 0x80}, 256)} {
		if streamingEnvelope(bad) != nil {
			t.Fatal("accepted invalid framing")
		}
	}
}
