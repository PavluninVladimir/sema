package vaultv3

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
	"io"
	"net/url"
	"time"

	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tink-crypto/tink-go/v2/aead/subtle"
	_ "modernc.org/sqlite"
)

// Archive хранит только шифртекст. Отдельная доверенная база хранит
// текущую ревизию и список полученных передач, вне каталога копий.
type Archive struct {
	dir, space string
	db         *sql.DB
}
type Receipt struct {
	Generation uint64
	Digest     [32]byte
}

func NewArchive(dir, trust, space string) (*Archive, error) {
	if !validID(space) || !filepath.IsAbs(dir) || !filepath.IsAbs(trust) {
		return nil, ErrInvalid
	}
	for _, p := range []string{dir, trust} {
		if err := os.MkdirAll(p, 0700); err != nil {
			return nil, ErrInvalid
		}
		st, e := os.Lstat(p)
		if e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return nil, ErrInvalid
		}
	}
	dir, e := filepath.EvalSymlinks(dir)
	if e != nil {
		return nil, ErrInvalid
	}
	trust, e = filepath.EvalSymlinks(trust)
	if e != nil || dir == trust || strings.HasPrefix(trust, dir+string(filepath.Separator)) || strings.HasPrefix(dir, trust+string(filepath.Separator)) {
		return nil, ErrInvalid
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(trust, "vault-"+space+".sqlite")}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, ErrInvalid
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("PRAGMA synchronous=FULL; CREATE TABLE IF NOT EXISTS head(id INTEGER PRIMARY KEY CHECK(id=1),generation INTEGER NOT NULL,digest BLOB NOT NULL,after_restore INTEGER NOT NULL); CREATE TABLE IF NOT EXISTS received(id BLOB PRIMARY KEY)"); e != nil {
		db.Close()
		return nil, ErrInvalid
	}
	return &Archive{dir, space, db}, nil
}
func (a *Archive) Close() error { return a.db.Close() }
func (a *Archive) Head() (Receipt, error) {
	var r Receipt
	var d []byte
	e := a.db.QueryRow("SELECT generation,digest FROM head WHERE id=1").Scan(&r.Generation, &d)
	if e != nil || r.Generation == 0 || len(d) != 32 {
		return Receipt{}, ErrInvalid
	}
	copy(r.Digest[:], d)
	return r, nil
}

func (a *Archive) path(r Receipt) string {
	return filepath.Join(a.dir, fmt.Sprintf("%x.sv3", r.Digest))
}
func (a *Archive) Backup() ([]byte, Receipt, error) {
	r, e := a.Head()
	if e != nil {
		return nil, Receipt{}, ErrInvalid
	}
	path := a.path(r)
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return nil, Receipt{}, ErrInvalid
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, Receipt{}, ErrInvalid
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(info, st) || !st.Mode().IsRegular() || st.Size() > MaxPayload+1024 {
		return nil, Receipt{}, ErrInvalid
	}
	b, e := io.ReadAll(io.LimitReader(f, MaxPayload+1025))
	if e != nil || sha256.Sum256(b) != r.Digest {
		return nil, Receipt{}, ErrInvalid
	}
	return b, r, nil
}

func (a *Archive) publish(prev, next Receipt, b []byte, id *[32]byte, floor int64, check func() bool) error {
	if next.Generation == 0 || next.Digest != sha256.Sum256(b) {
		return ErrInvalid
	}
	f, e := os.CreateTemp(a.dir, ".pending-")
	if e != nil {
		return ErrInvalid
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil || os.Rename(f.Name(), a.path(next)) != nil {
		return ErrInvalid
	}
	dir, e := os.Open(a.dir)
	if e != nil {
		return ErrInvalid
	}
	e = dir.Sync()
	dir.Close()
	if e != nil {
		return ErrInvalid
	}
	tx, e := a.db.Begin()
	if e != nil {
		return ErrInvalid
	}
	defer tx.Rollback()
	if id != nil {
		if _, e = tx.Exec("INSERT INTO received VALUES(?)", id[:]); e != nil {
			return ErrInvalid
		}
	}
	if prev.Generation == 0 {
		_, e = tx.Exec("INSERT INTO head VALUES(1,?,?,?)", next.Generation, next.Digest[:], floor)
	} else {
		var res sql.Result
		res, e = tx.Exec("UPDATE head SET generation=?,digest=? WHERE id=1 AND generation=? AND digest=?", next.Generation, next.Digest[:], prev.Generation, prev.Digest[:])
		if e == nil {
			if n, x := res.RowsAffected(); x != nil || n != 1 {
				return ErrInvalid
			}
		}
	}
	if e != nil || (check != nil && !check()) || tx.Commit() != nil {
		return ErrInvalid
	}
	return nil
}

// Стабильная обёртка ключа позволяет сохранить ключ восстановления при
// обычном редактировании. Ревизия и вся обёртка входят в AAD снимка.
const rootLen = dataOffset + overhead + 32
const archiveHeader = 4 + 8 + rootLen

func (a *Archive) Initialize(password []byte, rows []Record, save func([]byte) bool) error {
	return a.initialize(password, rows, save, 0)
}
func (a *Archive) initialize(password []byte, rows []Record, save func([]byte) bool, floor int64) error {
	var n int
	if save == nil || a.db.QueryRow("SELECT count(*) FROM head").Scan(&n) != nil || n != 0 {
		return ErrInvalid
	}
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	root, _, recovery, e := Create(a.space, password, key)
	if e != nil {
		return ErrInvalid
	}
	defer clear(recovery)
	b, r, e := encodeSnapshot(root, key, 1, rows)
	if e != nil || !save(recovery) {
		return ErrInvalid
	}
	return a.publish(Receipt{}, r, b, nil, floor, nil)
}

func encodeSnapshot(root, key []byte, g uint64, rows []Record) ([]byte, Receipt, error) {
	if g == 0 || len(root) != rootLen || len(key) != 32 {
		return nil, Receipt{}, ErrInvalid
	}
	data, e := Pack(rows)
	if e != nil {
		return nil, Receipt{}, e
	}
	defer clear(data)
	h := append(binary.BigEndian.AppendUint64([]byte("SVA1"), g), root...)
	aead, e := subtle.NewAESGCMSIV(key)
	if e != nil {
		return nil, Receipt{}, ErrInvalid
	}
	enc, e := aead.Encrypt(data, h)
	if e != nil {
		return nil, Receipt{}, ErrInvalid
	}
	b := append(h, enc...)
	return b, Receipt{g, sha256.Sum256(b)}, nil
}

func decodeSnapshot(space string, r Receipt, b, password []byte, recovery bool) ([]byte, []byte, error) {
	if len(b) < archiveHeader+overhead || len(b) > archiveHeader+MaxPayload+overhead || !bytes.Equal(b[:4], []byte("SVA1")) || r.Generation == 0 || binary.BigEndian.Uint64(b[4:]) != r.Generation || sha256.Sum256(b) != r.Digest {
		return nil, nil, ErrInvalid
	}
	root := b[12:archiveHeader]
	key, e := open(space, Anchor{1, sha256.Sum256(root)}, root, password, recovery)
	if e != nil || len(key) != 32 {
		clear(key)
		return nil, nil, ErrInvalid
	}
	aead, e := subtle.NewAESGCMSIV(key)
	if e != nil {
		clear(key)
		return nil, nil, ErrInvalid
	}
	data, e := aead.Decrypt(b[archiveHeader:], b[:archiveHeader])
	if e == nil {
		_, e = unpack(data)
	}
	if e != nil {
		clear(key)
		clear(data)
		return nil, nil, ErrInvalid
	}
	return key, data, nil
}

// Restore принимает квитанцию из отдельного доверенного источника.
// Установка возможна только в пустое пространство с новым ключом.
func (a *Archive) Restore(r Receipt, b, recovery, password []byte, save func([]byte) bool) error {
	key, data, e := decodeSnapshot(a.space, r, b, recovery, true)
	if e != nil {
		return ErrInvalid
	}
	defer clear(key)
	defer clear(data)
	rows, _ := unpack(data)
	return a.initialize(password, sorted(rows), save, time.Now().Add(10*time.Minute).Unix())
}
func sorted(m map[string]Record) []Record {
	rows := make([]Record, 0, len(m))
	for _, r := range m {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows
}

func (a *Archive) change(password []byte, prev Receipt, id *[32]byte, check func() bool, edit func(map[string]Record) error) error {
	b, r, e := a.Backup()
	if e != nil || r != prev {
		return ErrInvalid
	}
	key, data, e := decodeSnapshot(a.space, r, b, password, false)
	if e != nil {
		return ErrInvalid
	}
	defer clear(key)
	defer clear(data)
	rows, _ := unpack(data)
	if edit(rows) != nil {
		return ErrInvalid
	}
	next, n, e := encodeSnapshot(b[12:archiveHeader], key, r.Generation+1, sorted(rows))
	if e != nil {
		return ErrInvalid
	}
	return a.publish(r, n, next, id, 0, check)
}

// Import не принимает открытых записей от вызывающего кода.
func (a *Archive) Import(password []byte, prev Receipt, packet []byte, from *mldsa87.PublicKey, to hpke.PrivateKey, approve func(Transfer) bool) error {
	return Receive(a.space, packet, from, to, func(p Transfer, data []byte) error {
		var floor int64
		if approve == nil || a.db.QueryRow("SELECT after_restore FROM head WHERE id=1").Scan(&floor) != nil || p.Until <= floor || !approve(p) {
			return ErrInvalid
		}

		if p.Space != sha256.Sum256([]byte(a.space)) {
			return ErrInvalid
		}
		incoming, e := unpack(data)
		if e != nil || len(incoming) == 0 {
			return ErrInvalid
		}
		return a.change(password, prev, &p.ID, func() bool { return time.Now().Unix() < p.Until }, func(rows map[string]Record) error {
			for k, v := range incoming {
				if _, exists := rows[k]; exists {
					return ErrInvalid
				}
				rows[k] = v
			}
			return nil
		})
	})
}
