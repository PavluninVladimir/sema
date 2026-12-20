package store

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

// В таблице нет адресов, имён подключений и ключей. Публикация привязана к
// выдаче, а не только к псевдониму, который можно использовать повторно.
type WorkspaceModel struct {
	Profile    string
	Label      string
	Deployment string
}

var modelCaption = regexp.MustCompile(`^[\pL\pN][\pL\pM\pN ._()+-]{0,79}$`)

func (s *Store) PublishWorkspaceModels(t *APIToken, space, account string, choices []WorkspaceModel) error {
	if !accountName.MatchString(account) || choices == nil {
		return ErrWorkspaceAccess
	}
	err := s.workspaceOwner(t, space, WorkspaceEvent{Operation: "models.replace", Member: account}, func(tx *sql.Tx) error {
		var id int64
		var expires string
		err := tx.QueryRow(`SELECT m.token_id,m.expires FROM workspace_members m JOIN api_tokens a ON a.id=m.token_id WHERE m.account=? AND a.revoked=''`, account).Scan(&id, &expires)
		if err != nil {
			return ErrWorkspaceAccess
		}
		if expires != "" {
			until, err := time.Parse(time.RFC3339Nano, expires)
			if err != nil || !time.Now().Before(until) {
				return ErrWorkspaceAccess
			}
		}
		if _, err = tx.Exec("DELETE FROM workspace_models WHERE token_id=?", id); err != nil {
			return err
		}
		for _, c := range choices {
			if !modelCaption.MatchString(c.Profile) || !modelCaption.MatchString(c.Label) || !deviceFingerprint.MatchString(c.Deployment) {
				return ErrWorkspaceAccess
			}
			if _, err = tx.Exec("INSERT INTO workspace_models(token_id,profile,label,deployment) VALUES(?,?,?,?)", id, c.Profile, c.Label, c.Deployment); err != nil {
				return err
			}
		}
		first := ""
		if len(choices) > 0 {
			first = choices[0].Profile
		}
		_, err = tx.Exec(`INSERT INTO workspace_model_order(token_id,first_profile,revision) VALUES(?,?,1)
 ON CONFLICT(token_id) DO UPDATE SET first_profile=excluded.first_profile,revision=revision+1,
 personal=CASE WHEN EXISTS (SELECT 1 FROM workspace_models m WHERE m.token_id=excluded.token_id AND m.profile=workspace_model_order.personal)
 THEN personal ELSE '' END`, id, first)
		return err
	})
	if err == nil {
		s.bumpSetting(FirstProfileKey)
	}
	return err
}

// FirstProfileKey задаёт порядок показа каталога. Не является разрешением на вызов.
const FirstProfileKey = "models.first_profile"

func (s *Store) WorkspaceModels(t *APIToken, space string, available map[string]bool, form *WorkspaceForm, preview bool) ([]WorkspaceModel, WorkspaceSetting, error) {
	var field WorkspaceSetting
	tx, err := s.db.Begin()
	if err != nil {
		return nil, field, err
	}
	defer tx.Rollback()
	m, _, err := membership(tx, t, space)
	if err != nil || space == "" {
		return nil, field, ErrWorkspaceAccess
	}
	field = WorkspaceSetting{Key: FirstProfileKey, Scope: "member", Kind: "choice", Source: "workspace"}
	var first, personal string
	err = tx.QueryRow("SELECT first_profile,personal,revision FROM workspace_model_order WHERE token_id=?", t.ID).Scan(&first, &personal, &field.Revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, field, err
	}
	rows, err := tx.Query("SELECT profile,label,deployment FROM workspace_models WHERE token_id=? ORDER BY profile,label", t.ID)
	if err != nil {
		return nil, field, err
	}
	defer rows.Close()
	var choices []WorkspaceModel
	for rows.Next() {
		var c WorkspaceModel
		if err := rows.Scan(&c.Profile, &c.Label, &c.Deployment); err != nil {
			return nil, field, err
		}
		if _, ok := available[c.Deployment]; !ok {
			continue
		}
		choices = append(choices, c)
		if !slices.Contains(field.Options, c.Profile) {
			field.Options = append(field.Options, c.Profile)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, field, err
	}
	if !slices.Contains(field.Options, first) {
		first = ""
	}
	if !slices.Contains(field.Options, personal) {
		personal = ""
	}
	field.Locked = len(field.Options) == 0
	if field.Locked {
		field.Reason = "Нет назначенных профилей. Запросите доступ у владельца."
	}
	apply := func(value string) {
		field.Source = "workspace"
		field.Defined = value != ""
		field.Value = nil
		field.Effective = nil
		if value != "" {
			field.Value = &value
			field.Effective = &value
			field.Source = "member"
		} else if first != "" {
			field.Effective = &first
		}
	}
	apply(personal)
	operation := "models.list"
	if form != nil {
		if form.Scope != "member" || form.Schema != 1 || len(form.Changes) != 1 {
			return nil, field, ErrSettingsFormat
		}
		edit := form.Changes[0]
		if edit.Key != FirstProfileKey || edit.Expected == nil || edit.Reset == (edit.Value != nil) {
			return nil, field, ErrSettingsFormat
		}
		if *edit.Expected != field.Revision {
			return nil, field, ErrSettingsStale
		}
		v := ""
		if !edit.Reset {
			if !slices.Contains(field.Options, *edit.Value) {
				return nil, field, ErrSettingsFormat
			}
			v = *edit.Value
		}
		if field.Locked {
			return nil, field, ErrSettingsFormat
		}
		apply(v)
		if preview {
			return choices, field, nil
		}
		res, err := tx.Exec("UPDATE workspace_model_order SET personal=?,revision=revision+1 WHERE token_id=? AND revision=?", v, t.ID, field.Revision)
		if err != nil {
			return nil, field, err
		}
		if k, err := res.RowsAffected(); err != nil || k != 1 {
			return nil, field, ErrSettingsStale
		}
		field.Revision++
		operation = "models.order"
		if edit.Reset {
			operation = "models.reset"
		}
	}
	if err = logWorkspace(tx, t, m, WorkspaceEvent{Operation: operation, Effect: workspace.Allow}); err != nil {
		return nil, field, err
	}
	if err = tx.Commit(); err != nil {
		return nil, field, err
	}
	if form != nil {
		s.bumpSetting(FirstProfileKey)
	}
	if field.Effective != nil {
		slices.SortStableFunc(choices, func(a, b WorkspaceModel) int {
			if a.Profile == b.Profile {
				return 0
			}
			if a.Profile == *field.Effective {
				return -1
			}
			if b.Profile == *field.Effective {
				return 1
			}
			return strings.Compare(a.Profile, b.Profile)
		})
	}
	return choices, field, nil
}
