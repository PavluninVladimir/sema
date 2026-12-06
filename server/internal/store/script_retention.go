package store

import (
	"encoding/json"
	"fmt"
	"time"
)

const ScriptCleanupLastKey = "scripts.cleanup.last"

type ScriptCleanupReport struct {
	Archive string  `json:"archive"`
	IDs     []int64 `json:"ids"`
}

type inactiveScript struct {
	id                  int64
	title, code, result string
	createdAt, lastRun  string
}

// DeleteBackedUpScripts сверяет с копией живые строки в той же транзакции,
// в которой удаляет их и запоминает источник восстановления.
func (s *Store) DeleteBackedUpScripts(snapshot *Store, archive string, before time.Time) (ScriptCleanupReport, error) {
	report := ScriptCleanupReport{Archive: archive}
	if archive == "" {
		return report, fmt.Errorf("не указан файл резервной копии")
	}
	candidates, err := snapshot.inactiveScripts(before)
	if err != nil || len(candidates) == 0 {
		return report, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	for _, script := range candidates {
		res, err := tx.Exec(`DELETE FROM scripts
			WHERE id = ? AND title = ? AND code = ? AND last_result = ? AND created_at = ? AND last_run = ?
			AND NOT EXISTS (SELECT 1 FROM tasks WHERE script_id = scripts.id)`,
			script.id, script.title, script.code, script.result, script.createdAt, script.lastRun)
		if err != nil {
			return ScriptCleanupReport{}, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return ScriptCleanupReport{}, err
		} else if n > 0 {
			report.IDs = append(report.IDs, script.id)
		}
	}
	if len(report.IDs) == 0 {
		return report, nil
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return ScriptCleanupReport{}, err
	}
	var previous string
	if err := tx.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key = ?), '')`, ScriptCleanupLastKey).Scan(&previous); err != nil {
		return ScriptCleanupReport{}, err
	}
	if err := writeSetting(tx, ScriptCleanupLastKey, string(raw)); err != nil {
		return ScriptCleanupReport{}, err
	}
	if err := tx.Commit(); err != nil {
		return ScriptCleanupReport{}, err
	}
	s.bumpSetting(ScriptCleanupLastKey)
	s.logSettingChange(SettingChange{Key: ScriptCleanupLastKey, Before: previous, After: string(raw), Service: true})
	s.touch("scripts", "settings:watch")
	return report, nil
}

func (s *Store) inactiveScripts(before time.Time) ([]inactiveScript, error) {
	rows, err := s.db.Query(`SELECT id, title, code, last_result, CAST(created_at AS TEXT), last_run FROM scripts
		WHERE julianday(coalesce(nullif(last_run, ''), created_at)) <= julianday(?)
		AND NOT EXISTS (SELECT 1 FROM tasks WHERE script_id = scripts.id)
		ORDER BY id`, fmtTime(before))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inactiveScript
	for rows.Next() {
		var row inactiveScript
		if err := rows.Scan(&row.id, &row.title, &row.code, &row.result, &row.createdAt, &row.lastRun); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// BeginScriptRun записывает вызов до исполнения и возвращает ту же версию
// скрипта. Если очистка успела удалить строку, исполнение не начнётся.
func (s *Store) BeginScriptRun(id int64) (string, error) {
	var code string
	err := s.db.QueryRow(`UPDATE scripts SET last_run = ? WHERE id = ? RETURNING code`, fmtTime(time.Now()), id).Scan(&code)
	return code, err
}
