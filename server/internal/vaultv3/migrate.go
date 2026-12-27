package vaultv3

import (
	"database/sql"
	"net/url"
	"path/filepath"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

// MigrateCopy читает согласованный снимок SQLite (без незавершённого WAL).
// Владелец явно задаёт соответствие имён старых паролей новым идентификаторам.
// Системные записи, чужие ключи, открытый текст и пустой выбор отклоняются.
func (a *Archive) MigrateCopy(path string, box *secret.Box, selection map[string]string, password []byte, save func([]byte) bool) error {
	if !filepath.IsAbs(path) || box == nil || len(selection) == 0 {
		return ErrInvalid
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return ErrInvalid
	}
	defer db.Close()
	var rows []Record
	defer func() {
		for _, r := range rows {
			clear(r.Value)
		}
	}()
	for name, id := range selection {
		var enc string
		if !validID(id) || db.QueryRow("SELECT value FROM secrets WHERE name=? AND kind='password' AND created_by='human'", name).Scan(&enc) != nil || !secret.Encrypted(enc) {
			return ErrInvalid
		}
		plain, e := box.Open(enc)
		if e != nil || plain == "" {
			return ErrInvalid
		}
		rows = append(rows, Record{id, Password, 1, []byte(plain)})
	}
	return a.Initialize(password, rows, save)
}
