package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/PavluninVladimir/sema/server/internal/secret"
)

const projectMemoryVaultPrefix = "_memory_threadfin_"
const ProjectMemoryVaultArea = "project-threadfin"
const ProjectMemoryVaultProject = "Микротик"
const ProjectMemoryVaultFirst = 3
const ProjectMemoryVaultLast = 10

var ErrProjectMemoryVault = errors.New("не удалось подтвердить содержимое и связи хранилища проекта")

type ProjectMemoryVaultRecord struct {
	ID   int
	Text string
}

// OpenProjectMemoryVault bypasses startup migrations. The target must be an
// existing local vault, with an established key and project schema.
func OpenProjectMemoryVault(path string, box *secret.Box) (*Store, error) {
	if box == nil || !filepath.IsAbs(path) {
		return nil, ErrProjectMemoryVault
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrProjectMemoryVault
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, ErrProjectMemoryVault
	}
	s := &Store{db: countedDB{db}, box: box}
	if closed, err := s.ClosedWorkspace(); err != nil || closed || s.Setting(VaultCheckKey, "") == "" {
		_ = db.Close()
		return nil, ErrProjectMemoryVault
	}
	if ok, known := s.KeyMatches(); !known || !ok {
		_ = db.Close()
		return nil, ErrProjectMemoryVault
	}
	return s, nil
}

func (s *Store) ReadProjectMemoryVault() ([]ProjectMemoryVaultRecord, error) {
	rows, err := s.db.Query(
		"SELECT id,kind,text FROM memories WHERE area=? AND id BETWEEN ? AND ? ORDER BY id",
		ProjectMemoryVaultArea, ProjectMemoryVaultFirst, ProjectMemoryVaultLast,
	)
	if err != nil {
		return nil, ErrProjectMemoryVault
	}
	defer rows.Close()
	var records []ProjectMemoryVaultRecord
	for rows.Next() {
		var record ProjectMemoryVaultRecord
		var kind string
		if err := rows.Scan(&record.ID, &kind, &record.Text); err != nil || kind != "fact" {
			return nil, ErrProjectMemoryVault
		}
		records = append(records, record)
	}
	if rows.Err() != nil || !validProjectMemoryRecords(records) {
		return nil, ErrProjectMemoryVault
	}
	return records, nil
}

func validProjectMemoryRecords(records []ProjectMemoryVaultRecord) bool {
	if len(records) != ProjectMemoryVaultLast-ProjectMemoryVaultFirst+1 {
		return false
	}
	for i, record := range records {
		if record.ID != ProjectMemoryVaultFirst+i || record.Text == "" ||
			len(record.Text) > 65536 || !utf8.ValidString(record.Text) {
			return false
		}
	}
	return true
}

func projectMemoryRecord(record ProjectMemoryVaultRecord) PersonalItem {
	return PersonalItem{
		ID:     fmt.Sprintf("%s%d", projectMemoryVaultPrefix, record.ID),
		Kind:   "note",
		Title:  projectMemoryTitle(record),
		Fields: map[string]string{"body": record.Text},
	}
}

var projectMemoryTitles = []struct {
	marker *regexp.Regexp
	title  string
}{
	{regexp.MustCompile("(?i)\\bwechat-wg-monitor\\b"), "Мониторинг VPS"},
	{regexp.MustCompile("(?i)\\bhome-hotspot\\b|сертификат"), "Сертификат портала"},
	{regexp.MustCompile("(?i)\\b(?:wg-awg-itg|wg-awg-fi|wg-to-vps)\\b"), "WireGuard · туннели"},
	{regexp.MustCompile("(?i)\\bwg-server\\b"), "WireGuard · сервер"},
	{regexp.MustCompile("(?i)\\bwebhook\\b|вебхук"), "Вебхук мониторинга"},
	{regexp.MustCompile("(?i)\\bhotspot\\b"), "Hotspot · пользователи"},
	{regexp.MustCompile("(?i)\\b(?:lte|apn)\\b"), "LTE · подключение"},
	{regexp.MustCompile("(?i)\\bssh\\b"), "SSH · пользователи"},
}

func projectMemoryTitle(record ProjectMemoryVaultRecord) string {
	for _, topic := range projectMemoryTitles {
		if topic.marker.MatchString(record.Text) {
			return topic.title
		}
	}
	return fmt.Sprintf("Защищённая запись %d", record.ID)
}

var maskedMemory = regexp.MustCompile("(?i)\\[(?:redacted|masked|секрет|скрыто|замаскировано)\\]|<redacted>|✱{3,}|•{3,}|[=:][ \\t]*\\\"?\\*{3,}")

func CountMaskedProjectMemoryRecords(records []ProjectMemoryVaultRecord) int {
	count := 0
	for _, record := range records {
		if maskedMemory.MatchString(record.Text) {
			count++
		}
	}
	return count
}

func (s *Store) VerifyProjectMemoryVault(project string, records []ProjectMemoryVaultRecord) error {
	if project == "" || s.box == nil || !validProjectMemoryRecords(records) {
		return ErrProjectMemoryVault
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ErrProjectMemoryVault
	}
	defer tx.Rollback()
	var title string
	if err := tx.QueryRow("SELECT name FROM personal_projects WHERE id=?", project).Scan(&title); err != nil || title != ProjectMemoryVaultProject {
		return ErrProjectMemoryVault
	}
	return s.verifyProjectMemoryVault(tx, project, records)
}

// ImportProjectMemoryVault preserves the exact source text under fixed IDs.
// A retry can only reuse an identical, readable record in the same project.
func (s *Store) ImportProjectMemoryVault(project string, records []ProjectMemoryVaultRecord) error {
	if project == "" || s.box == nil || !validProjectMemoryRecords(records) {
		return ErrProjectMemoryVault
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ErrProjectMemoryVault
	}
	defer tx.Rollback()
	var matches int
	err = tx.QueryRow("SELECT COUNT(*) FROM personal_projects WHERE name=?", ProjectMemoryVaultProject).Scan(&matches)
	if err != nil || matches != 1 {
		return ErrProjectMemoryVault
	}
	var title string
	if err := tx.QueryRow("SELECT name FROM personal_projects WHERE id=?", project).Scan(&title); err != nil || title != ProjectMemoryVaultProject {
		return ErrProjectMemoryVault
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, record := range records {
		item := projectMemoryRecord(record)
		raw, err := json.Marshal(item)
		if err != nil {
			return ErrProjectMemoryVault
		}
		cipher, err := s.box.Seal(string(raw))
		if err != nil || !secret.Encrypted(cipher) {
			return ErrProjectMemoryVault
		}
		if _, err := tx.Exec(
			"INSERT INTO secrets(name,kind,value,public,note,created,created_by) VALUES(?,?,?,'','',?,?) ON CONFLICT(name) DO NOTHING",
			item.ID, personalKind, cipher, now, SecretByCore,
		); err != nil {
			return ErrProjectMemoryVault
		}
		if _, err := tx.Exec("INSERT INTO project_secrets(project,secret_id) VALUES(?,?) ON CONFLICT DO NOTHING", project, item.ID); err != nil {
			return ErrProjectMemoryVault
		}
	}
	if err := s.verifyProjectMemoryVault(tx, project, records); err != nil || tx.Commit() != nil {
		return ErrProjectMemoryVault
	}
	tx, err = s.db.Begin()
	if err != nil {
		return ErrProjectMemoryVault
	}
	defer tx.Rollback()
	return s.verifyProjectMemoryVault(tx, project, records)
}

func (s *Store) verifyProjectMemoryVault(tx *sql.Tx, project string, records []ProjectMemoryVaultRecord) error {
	for _, record := range records {
		item := projectMemoryRecord(record)
		var cipher string
		err := tx.QueryRow("SELECT value FROM secrets WHERE name=? AND kind=? AND created_by=?",
			item.ID, personalKind, SecretByCore).Scan(&cipher)
		if err != nil || !secret.Encrypted(cipher) {
			return ErrProjectMemoryVault
		}
		plain, err := s.box.Open(cipher)
		expected, marshalErr := json.Marshal(item)
		if err != nil || marshalErr != nil || plain != string(expected) {
			return ErrProjectMemoryVault
		}
		var linked, elsewhere bool
		err = tx.QueryRow(
			"SELECT EXISTS(SELECT 1 FROM project_secrets WHERE project=? AND secret_id=?), EXISTS(SELECT 1 FROM project_secrets WHERE project<>? AND secret_id=?)",
			project, item.ID, project, item.ID,
		).Scan(&linked, &elsewhere)
		if err != nil || !linked || elsewhere {
			return ErrProjectMemoryVault
		}
	}
	return nil
}

// ReadVerifiedProjectMemoryVault is for the local cleanup command only.
// Its return value contains secret text and must not enter any DTO or log.
func (s *Store) ReadVerifiedProjectMemoryVault(project string) (map[int64]string, error) {
	if project == "" || s.box == nil {
		return nil, ErrProjectMemoryVault
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, ErrProjectMemoryVault
	}
	defer tx.Rollback()
	var title string
	if err := tx.QueryRow("SELECT name FROM personal_projects WHERE id=?", project).Scan(&title); err != nil || title != ProjectMemoryVaultProject {
		return nil, ErrProjectMemoryVault
	}
	var records []ProjectMemoryVaultRecord
	out := make(map[int64]string)
	for id := ProjectMemoryVaultFirst; id <= ProjectMemoryVaultLast; id++ {
		var cipher string
		record := ProjectMemoryVaultRecord{ID: id}
		item := projectMemoryRecord(record)
		if err := tx.QueryRow("SELECT value FROM secrets WHERE name=? AND kind=? AND created_by=?",
			item.ID, personalKind, SecretByCore).Scan(&cipher); err != nil || !secret.Encrypted(cipher) {
			return nil, ErrProjectMemoryVault
		}
		plain, err := s.box.Open(cipher)
		if err != nil || json.Unmarshal([]byte(plain), &item) != nil {
			return nil, ErrProjectMemoryVault
		}
		record.Text = item.Fields["body"]
		out[int64(id)] = record.Text
		records = append(records, record)
	}
	if !validProjectMemoryRecords(records) || s.verifyProjectMemoryVault(tx, project, records) != nil {
		return nil, ErrProjectMemoryVault
	}
	return out, nil
}
