package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

const WorkspaceScope = "workspace"

var ErrWorkspaceAccess = errors.New("доступ к пространству закрыт")
var deviceFingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
var accountName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// Одно хранилище принадлежит одному экземпляру. Старые материалы не получают
// автоматической выдачи. Членство действует только в этой базе.
func (s *Store) migrateWorkspace() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`
 CREATE TABLE IF NOT EXISTS workspace (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  id TEXT NOT NULL UNIQUE,
  blocked TEXT NOT NULL DEFAULT '[]'
 );
 CREATE TABLE IF NOT EXISTS profile_origin (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1) REFERENCES workspace(singleton),
  workspace_id TEXT NOT NULL,
  node_id TEXT NOT NULL
 );
 CREATE TABLE IF NOT EXISTS workspace_members (
  account TEXT PRIMARY KEY,
  token_id INTEGER NOT NULL UNIQUE REFERENCES api_tokens(id),
  role TEXT NOT NULL,
  expires TEXT NOT NULL DEFAULT ''
 );
 CREATE TABLE IF NOT EXISTS workspace_devices (
  token_id INTEGER PRIMARY KEY REFERENCES workspace_members(token_id) ON DELETE CASCADE,
  certificate TEXT NOT NULL CHECK(length(certificate)=64)
 );
 CREATE TABLE IF NOT EXISTS workspace_model_order (
  token_id INTEGER PRIMARY KEY REFERENCES workspace_members(token_id) ON DELETE CASCADE,
  first_profile TEXT NOT NULL, personal TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL
 );
 CREATE TABLE IF NOT EXISTS workspace_models (
  token_id INTEGER NOT NULL REFERENCES workspace_members(token_id) ON DELETE CASCADE,
  profile TEXT NOT NULL, label TEXT NOT NULL, deployment TEXT NOT NULL,
  PRIMARY KEY(token_id,profile,label), UNIQUE(token_id,profile,deployment)
 );
 CREATE TABLE IF NOT EXISTS workspace_rules (
  account TEXT NOT NULL REFERENCES workspace_members(account) ON DELETE CASCADE,
  file_id INTEGER NOT NULL,
  digest TEXT NOT NULL,
  action TEXT NOT NULL,
  effect TEXT NOT NULL,
  PRIMARY KEY(account,file_id,action)
 );
 CREATE TABLE IF NOT EXISTS workspace_sources (
 result TEXT NOT NULL, source TEXT NOT NULL, PRIMARY KEY(result,source)
 );
 CREATE INDEX IF NOT EXISTS workspace_sources_reverse ON workspace_sources(source,result);
 CREATE TABLE IF NOT EXISTS workspace_facts (
 account TEXT NOT NULL REFERENCES workspace_members(account) ON DELETE CASCADE,
 memory_id INTEGER NOT NULL, digest TEXT NOT NULL, action TEXT NOT NULL, effect TEXT NOT NULL,
 PRIMARY KEY(account,memory_id,action)
 );
 CREATE TRIGGER IF NOT EXISTS workspace_file_changed AFTER UPDATE OF sha256,filename,extracted ON attachments
 WHEN NEW.sha256<>OLD.sha256 OR NEW.filename<>OLD.filename OR NEW.extracted<>OLD.extracted
 BEGIN DELETE FROM workspace_rules WHERE file_id=OLD.id; END;
 CREATE TRIGGER IF NOT EXISTS workspace_file_removed AFTER DELETE ON attachments
 BEGIN DELETE FROM workspace_rules WHERE file_id=OLD.id; END;`); err != nil {
		return err
	}
	// The mutable workspace ID rotates when a copy is sealed. Its origin
	// belongs to the workspace slot and keeps the original ID as metadata.
	var referencesCurrentID bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_list('profile_origin') WHERE "from"='workspace_id')`).Scan(&referencesCurrentID); err != nil {
		return err
	}
	if referencesCurrentID {
		if _, err := tx.Exec(`
 ALTER TABLE profile_origin RENAME TO profile_origin_previous;
 CREATE TABLE profile_origin (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1) REFERENCES workspace(singleton),
  workspace_id TEXT NOT NULL,
  node_id TEXT NOT NULL
 );
 INSERT INTO profile_origin SELECT singleton,workspace_id,node_id FROM profile_origin_previous;
 DROP TABLE profile_origin_previous;`); err != nil {
			return err
		}
	}
	if err = migrateWorkspaceSettings(tx); err != nil {
		return err
	}
	if err = migrateTransfer(tx); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO workspace(singleton,id) VALUES(1,?) ON CONFLICT(singleton) DO NOTHING", "ws_"+rand.Text()); err != nil {
		return err
	}
	return tx.Commit()
}

type WorkspaceGrant struct {
	DeviceCertificate string               `json:"device_certificate,omitempty"`
	Account           string               `json:"account"`
	Role              workspace.Role       `json:"role"`
	Expires           *time.Time           `json:"expires,omitempty"`
	Rules             []workspace.Rule     `json:"rules"`
	Facts             []workspace.FactRule `json:"facts,omitempty"`
}

// Удостоверение возвращается только при выдаче. Повторная выдача той же
// учётной записи в одной транзакции закрывает прежний ключ и старые правила.
func issueWorkspace(tx *sql.Tx, g WorkspaceGrant) (string, error) {
	if !accountName.MatchString(g.Account) || !g.Role.Valid() {
		return "", ErrWorkspaceAccess
	}
	expires := ""
	if g.Expires != nil {
		if !time.Now().Before(*g.Expires) {
			return "", ErrWorkspaceAccess
		}
		expires = g.Expires.UTC().Format(time.RFC3339Nano)
	}
	if err := removeWorkspaceMember(tx, g.Account); err != nil {
		return "", err
	}
	secret, err := addAPIToken(tx, "пространство", []string{WorkspaceScope})
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(`INSERT INTO workspace_members(account,token_id,role,expires)
 VALUES(?,(SELECT id FROM api_tokens WHERE hash=?),?,?)`, g.Account, HashSecret(secret), g.Role, expires); err != nil {
		return "", err
	}
	if g.DeviceCertificate != "" {
		if !deviceFingerprint.MatchString(g.DeviceCertificate) {
			return "", ErrWorkspaceAccess
		}
		if _, err = tx.Exec(`INSERT INTO workspace_devices(token_id,certificate)
          SELECT token_id,? FROM workspace_members WHERE account=?`, g.DeviceCertificate, g.Account); err != nil {
			return "", err
		}
	}
	for _, r := range g.Rules {
		if !r.Valid() {
			return "", ErrWorkspaceAccess
		}
		// Выдача ограничена версией файла. Старый файл без известного хэша
		// можно выдать только после завершения его индексации.
		result, err := tx.Exec(`INSERT INTO workspace_rules(account,file_id,digest,action,effect)
   SELECT ?,id,sha256,?,? FROM attachments WHERE id=? AND sha256<>''`, g.Account, r.Action, r.Effect, r.File)
		if err != nil {
			return "", err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return "", ErrWorkspaceAccess
		}
	}
	for _, f := range g.Facts {
		if err := grantFact(tx, g.Account, f); err != nil {
			return "", err
		}
	}
	return secret, nil
}

func removeWorkspaceMember(tx *sql.Tx, account string) error {
	if _, err := tx.Exec(`UPDATE api_tokens SET revoked=? WHERE id=(SELECT token_id FROM workspace_members WHERE account=?) AND revoked=''`, time.Now().UTC().Format(time.RFC3339), account); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM workspace_facts WHERE account=?", account); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM workspace_rules WHERE account=?", account); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM workspace_members WHERE account=?", account)
	return err
}

// InitWorkspaceOwner доступен только при локальном запуске с замком данных.
// Сначала сохранить пропуск, затем фиксировать его хэш в базе.
func (s *Store) InitWorkspaceOwner(save func(string) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM workspace_members m JOIN api_tokens t ON m.token_id=t.id WHERE m.role=? AND t.revoked='')`, workspace.Owner).Scan(&exists); err != nil {
		return err
	}
	if exists || save == nil {
		return ErrWorkspaceAccess
	}
	key, err := issueWorkspace(tx, WorkspaceGrant{Account: "owner", Role: workspace.Owner})
	if err != nil {
		return err
	}
	if err = save(key); err != nil {
		return err
	}
	return tx.Commit()
}

func membership(tx *sql.Tx, t *APIToken, space string) (workspace.Membership, []workspace.Action, error) {
	var m workspace.Membership
	var blocked []workspace.Action
	if t == nil || t.ID <= 0 || t.Hash == "" || !t.Revoked.IsZero() {
		return m, nil, ErrWorkspaceAccess
	}
	var expires, raw string
	err := tx.QueryRow(`SELECT w.id,m.account,m.role,m.expires,w.blocked
 FROM workspace w CROSS JOIN workspace_members m JOIN api_tokens t ON t.id=m.token_id
 LEFT JOIN workspace_devices d ON d.token_id=m.token_id
 WHERE t.id=? AND t.hash=? AND t.revoked='' AND t.scopes=?
 AND (d.token_id IS NULL OR d.certificate=?)`, t.ID, t.Hash, WorkspaceScope, t.WorkspaceCertificate).Scan(&m.Workspace, &m.Account, &m.Role, &expires, &raw)
	if err != nil || space != "" && m.Workspace != space || json.Unmarshal([]byte(raw), &blocked) != nil {
		return workspace.Membership{}, nil, ErrWorkspaceAccess
	}
	if expires != "" {
		until, err := time.Parse(time.RFC3339Nano, expires)
		if err != nil {
			return workspace.Membership{}, nil, ErrWorkspaceAccess
		}
		m.Expires = &until
	}
	if !m.Active(time.Now()) {
		return workspace.Membership{}, nil, ErrWorkspaceAccess
	}
	return m, blocked, nil
}

func (s *Store) WorkspaceSelf(t *APIToken) (workspace.Membership, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return workspace.Membership{}, err
	}
	defer tx.Rollback()
	m, _, err := membership(tx, t, "")
	return m, err
}

func (s *Store) workspaceOwner(t *APIToken, space string, event WorkspaceEvent, write func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	m, _, err := membership(tx, t, space)
	if err != nil || space == "" {
		return ErrWorkspaceAccess
	}
	if m.Role != workspace.Owner {
		event.Member = ""
		event.Effect = workspace.Deny
		if logWorkspace(tx, t, m, event) == nil {
			_ = tx.Commit()
		}
		return ErrWorkspaceAccess
	}
	if err = write(tx); err != nil {
		return err
	}
	event.Effect = workspace.Allow
	if err = logWorkspace(tx, t, m, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GrantWorkspace(t *APIToken, space string, g WorkspaceGrant) (string, error) {
	var key string
	err := s.workspaceOwner(t, space, WorkspaceEvent{Operation: "grant", Member: g.Account}, func(tx *sql.Tx) error {
		if g.Account == "owner" || g.Role == workspace.Owner {
			return ErrWorkspaceAccess
		}
		var err error
		key, err = issueWorkspace(tx, g)
		return err
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

func (s *Store) RevokeWorkspace(t *APIToken, space, account string) error {
	return s.workspaceOwner(t, space, WorkspaceEvent{Operation: "revoke", Member: account}, func(tx *sql.Tx) error {
		if !accountName.MatchString(account) || account == "owner" {
			return ErrWorkspaceAccess
		}
		return removeWorkspaceMember(tx, account)
	})
}

func (s *Store) SetWorkspaceBlocks(t *APIToken, space string, actions []workspace.Action) error {
	return s.workspaceOwner(t, space, WorkspaceEvent{Operation: "blocks"}, func(tx *sql.Tx) error {
		if actions == nil {
			return ErrWorkspaceAccess
		}
		for _, a := range actions {
			if !a.Valid() {
				return ErrWorkspaceAccess
			}
		}
		raw, err := json.Marshal(actions)
		if err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE workspace SET blocked=? WHERE id=?", string(raw), space)
		return err
	})
}

// WorkspaceDecision выдаёт хэш только внутреннему читателю с разрешением.
// Проверка заново получает членство, правило и запреты в одном снимке SQLite.
func (s *Store) WorkspaceDecision(t *APIToken, space string, file int64, a workspace.Action) (workspace.Decision, string) {
	return s.workspacePermission(t, space, file, a, "preview", "")
}

// WorkspaceFileVersion перед чтением возвращает разрешённую версию. После
// чтения сверяет фактические байты и фиксирует единственный итог выдачи.
func (s *Store) WorkspaceFileVersion(t *APIToken, space string, file int64, actual *string) string {
	stage, version := "start", ""
	if actual != nil {
		stage, version = "read", *actual
	}
	_, digest := s.workspacePermission(t, space, file, workspace.View, stage, version)
	return digest
}

func (s *Store) workspacePermission(t *APIToken, space string, file int64, a workspace.Action, stage, actual string) (workspace.Decision, string) {
	deny := workspace.Decision{Effect: workspace.Deny, Reason: "Доступ закрыт."}
	if space == "" || file <= 0 || !a.Valid() {
		return deny, ""
	}
	tx, err := s.db.Begin()
	if err != nil {
		return deny, ""
	}
	defer tx.Rollback()
	m, blocked, err := membership(tx, t, space)
	if err != nil {
		return deny, ""
	}
	finish := func(d workspace.Decision, version string) (workspace.Decision, string) {
		if stage == "read" && actual != version {
			d = deny
		}
		if stage == "start" && d.Effect == workspace.Allow {
			return d, version
		}
		if d.Effect != workspace.Allow {
			version = ""
		}
		operation := "read"
		if stage == "preview" {
			operation = "decision." + string(a)
		}
		if logWorkspace(tx, t, m, WorkspaceEvent{Operation: operation, File: file, Version: version, Effect: d.Effect}) != nil || tx.Commit() != nil {
			return deny, ""
		}
		return d, version
	}
	var digest string
	r := workspace.Rule{File: file, Action: a}
	err = tx.QueryRow(`SELECT r.effect,r.digest FROM workspace_rules r JOIN attachments f ON f.id=r.file_id AND f.sha256=r.digest
 WHERE r.account=? AND r.file_id=? AND r.action=?`, m.Account, file, a).Scan(&r.Effect, &digest)
	if err != nil || digest == "" {
		return finish(deny, "")
	}
	d := workspace.Decide(m, time.Now(), space, file, a, blocked, []workspace.Rule{r})
	return finish(d, digest)
}
