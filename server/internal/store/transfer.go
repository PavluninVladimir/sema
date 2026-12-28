package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	TransferTTL      = 15 * time.Minute
	TransferMaxBytes = 4 << 20
	transferMaxItems = 1000
)

var (
	ErrTransferInvalid  = errors.New("проверьте параметры переноса")
	ErrTransferConflict = errors.New("данные или версия переноса изменились")
	ErrTransferExpired  = errors.New("срок переноса истёк. Подготовьте его заново")
	ErrTransferLarge    = errors.New("выбранные данные превышают предел переноса")
)

var transferSections = []string{"tasks", "calendar", "notes"}
var transferWorkspaceID = regexp.MustCompile(`^ws_[a-zA-Z0-9]{1,80}$`)

func migrateTransfer(tx *sql.Tx) error {
	_, err := tx.Exec(`
 CREATE TABLE IF NOT EXISTS transfer_plans (
   id TEXT PRIMARY KEY, destination TEXT NOT NULL, sections TEXT NOT NULL,
   revision TEXT NOT NULL, digest TEXT NOT NULL, expires TEXT NOT NULL, revoked INTEGER NOT NULL DEFAULT 0
 );
 CREATE TABLE IF NOT EXISTS transfer_intents (
   id TEXT PRIMARY KEY, owner INTEGER NOT NULL, source TEXT NOT NULL, destination TEXT NOT NULL,
   sections TEXT NOT NULL, expires TEXT NOT NULL, state TEXT NOT NULL,
   revision TEXT NOT NULL DEFAULT '', digest TEXT NOT NULL DEFAULT '', receipt TEXT NOT NULL DEFAULT ''
 );
 CREATE TABLE IF NOT EXISTS transfer_items (
   source TEXT NOT NULL, section TEXT NOT NULL, source_id TEXT NOT NULL,
   destination_id TEXT NOT NULL, transfer_id TEXT NOT NULL REFERENCES transfer_intents(id),
   source_digest TEXT NOT NULL, local_digest TEXT NOT NULL,
   PRIMARY KEY(source,section,source_id), UNIQUE(section,destination_id)
 );
 CREATE INDEX IF NOT EXISTS transfer_items_batch ON transfer_items(transfer_id);
`)
	return err
}

type TransferSection struct {
	ID        string `json:"id"`
	Count     int    `json:"count"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type TransferSource struct {
	Workspace string            `json:"workspace"`
	Mode      string            `json:"mode"`
	Sections  []TransferSection `json:"sections"`
}

type TransferIdentity struct {
	ID          string `json:"transfer_id"`
	Source      string `json:"source_workspace"`
	Destination string `json:"destination_workspace"`
}

type TransferVersion struct {
	Revision string `json:"revision"`
	Digest   string `json:"digest"`
}

type TransferPlan struct {
	TransferIdentity
	TransferVersion
	Expires  time.Time         `json:"expires_at"`
	Sections []TransferSection `json:"sections"`
}

type TransferIntent struct {
	TransferIdentity
	Sections []string  `json:"sections"`
	Expires  time.Time `json:"expires_at"`
	State    string    `json:"state"`
}

type TransferCounts struct {
	Tasks    int `json:"tasks"`
	Calendar int `json:"calendar"`
	Notes    int `json:"notes"`
}

func (c *TransferCounts) count(section string) *int {
	switch section {
	case "tasks":
		return &c.Tasks
	case "calendar":
		return &c.Calendar
	case "notes":
		return &c.Notes
	}
	return nil
}

type TransferReceipt struct {
	TransferIntent
	Inserted   TransferCounts `json:"inserted"`
	Duplicates TransferCounts `json:"duplicates"`
}

type TransferProject struct {
	SourceID string `json:"source_id"`
	Name     string `json:"name"`
}

type TransferTask struct {
	SourceID string `json:"source_id"`
	Title    string `json:"title"`
	Due      string `json:"due,omitempty"`
	Project  string `json:"project_id,omitempty"`
	Started  bool   `json:"started"`
	Done     bool   `json:"done"`
}

type TransferCalendar struct {
	SourceID  string `json:"source_id"`
	Title     string `json:"title"`
	AllDay    bool   `json:"all_day"`
	Busy      bool   `json:"busy"`
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	StartDate string `json:"start_date,omitempty"`
	EndDate   string `json:"end_date,omitempty"`
	Zone      string `json:"zone,omitempty"`
}

type TransferNote struct {
	SourceID string `json:"source_id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Project  string `json:"project_id,omitempty"`
}

type TransferBundle struct {
	TransferIdentity
	TransferVersion
	Sections []string           `json:"sections"`
	Projects []TransferProject  `json:"projects"`
	Tasks    []TransferTask     `json:"tasks"`
	Calendar []TransferCalendar `json:"calendar"`
	Notes    []TransferNote     `json:"notes"`
}

type TransferApplyRequest struct {
	Confirmed bool           `json:"confirmed"`
	Bundle    TransferBundle `json:"bundle"`
}

func (b TransferBundle) applyRequestSize() int {
	if b.Digest == "" {
		b.Digest = strings.Repeat("0", 2*sha256.Size)
	}
	return len(encode(TransferApplyRequest{Confirmed: true, Bundle: b}))
}

func (b TransferBundle) digest() string {
	b.Digest = ""
	return hash([]byte(encode(b)))
}

func validTransferSections(sections []string) bool {
	if len(sections) == 0 || len(sections) > len(transferSections) {
		return false
	}
	var seen = map[string]bool{}
	for _, id := range sections {
		if !slices.Contains(transferSections, id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func orderedTransferSections(sections []string) []string {
	order := make([]string, 0, len(sections))
	for _, id := range transferSections {
		if slices.Contains(sections, id) {
			order = append(order, id)
		}
	}
	return order
}

func transferRef(s string) bool {
	return s != "" && len(s) <= 180 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func transferDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func transferMode(tx *sql.Tx) (string, error) {
	var mode string
	err := tx.QueryRow("SELECT value FROM settings WHERE key=?", ProfileMode.Key).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return ProfileMode.Default, nil
	}
	return mode, err
}
