package engine

import (
	"encoding/base64"
	"regexp"
	"strings"

	"github.com/PavluninVladimir/sema/server/internal/journal"
)

var (
	memoryPrivateKeyPEM        = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	memoryCredentialAssignment = regexp.MustCompile(`(?im)(?:^|[^\pL\pN_-])(?:password|passwd|(?:hotspot[ _-]+)?пароль|private[ _-]?key|preshared[ _-]?key|wpa[ _-]?pre[ _-]?shared[ _-]?key)["']?[\t ]*[:=][\t ]*["']?[^\s"',}<>]`)
	memoryBase64Words          = regexp.MustCompile(`[A-Za-z0-9+/=]+`)
)

// memoryCredentialKind returns only a fixed label for the rule that matched.
func memoryCredentialKind(text string) string {
	switch {
	case memoryPrivateKeyPEM.MatchString(text):
		return "закрытый ключ"
	case memoryCredentialAssignment.MatchString(text):
		return "значение учётных данных"
	case journal.Mask(text, nil) != text:
		return "формат секрета"
	}
	// WireGuard keys can also be pasted without a label. A canonical standard
	// base64 value that decodes to 32 bytes also matches some public keys and hashes.
	for _, token := range memoryBase64Words.FindAllString(text, -1) {
		if len(token) != 44 || !strings.HasSuffix(token, "=") {
			continue
		}
		if value, err := base64.StdEncoding.Strict().DecodeString(token); err == nil && len(value) == 32 {
			return "32-байтовый ключ в Base64"
		}
	}
	return ""
}
