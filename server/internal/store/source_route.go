package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const sourceRouteSchema = `CREATE TABLE IF NOT EXISTS source_routes(
 kind TEXT NOT NULL, resource TEXT NOT NULL, executor TEXT NOT NULL,
 mode TEXT NOT NULL, fields TEXT NOT NULL, PRIMARY KEY(kind,resource));` + mailReturnSchema

type SourceRoute struct {
	Kind, ID, Executor, Mode string
	Fields                   []string
}

// Роль задаёт процесс при запуске. Её нельзя сменить запросом клиента.
func (s *Store) SetSourceDesk(desk bool) { s.sourceDesk.Store(desk) }

func (s *Store) IsSourceDesk() bool { return s.sourceDesk.Load() }

func (s *Store) SourceExecutors() (map[string]string, error) {
	agents, err := s.Agents()
	if err != nil {
		return nil, err
	}
	out := map[string]string{"local": "Этот экземпляр Сёмы", "server": "Серверный Сёма"}
	for _, a := range agents {
		if a.State == AgentOK && (a.Role == "" || a.Role == "житель") && a.Fingerprint != "" {
			out["agent:"+a.Fingerprint] = a.Name
		}
	}
	return out, nil
}

func (s *Store) validateSourceExecutor(executor string) error {
	switch executor {
	case "local", "auto", "server":
		return nil
	}
	choices, err := s.SourceExecutors()
	if err != nil {
		return err
	}
	if _, ok := choices[executor]; !ok {
		return errors.New("устройство недоступно или отозвано")
	}
	return nil
}

func (r SourceRoute) validate() error {
	if strings.TrimSpace(r.ID) == "" || len(r.ID) > 1024 {
		return errors.New("не задан источник")
	}
	if r.Executor != "local" && r.Executor != "server" && !strings.HasPrefix(r.Executor, "agent:") && !(r.Kind == "task" && r.Executor == "auto") {
		return errors.New("неизвестный исполнитель")
	}
	switch r.Kind {
	case "task":
		id, err := strconv.ParseInt(r.ID, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != r.ID || r.Mode != "" || len(r.Fields) != 0 {
			return errors.New("неверное назначение задачи")
		}
		return nil
	case "mail", "calendar":
	default:
		return errors.New("неизвестный тип источника")
	}
	if r.Mode == "query" && len(r.Fields) == 0 {
		return nil
	}
	if r.Mode != "copy" || len(r.Fields) == 0 {
		return errors.New("проверьте состав копии")
	}
	seen := map[string]bool{}
	for _, f := range r.Fields {
		valid := r.Kind == "mail" && (f == "headers" || f == "body" || f == "attachments") || r.Kind == "calendar" && len(r.Fields) == 1 && (f == "busy" || f == "events")
		if !valid || seen[f] {
			return fmt.Errorf("недопустимое поле копии %q", f)
		}
		seen[f] = true
	}
	return nil
}

func (s *Store) SourceRoute(kind, id string) (SourceRoute, error) {
	r := SourceRoute{Kind: kind, ID: id}
	var fields string
	err := s.db.QueryRow("SELECT executor,mode,fields FROM source_routes WHERE kind=? AND resource=?", kind, id).Scan(&r.Executor, &r.Mode, &fields)
	if errors.Is(err, sql.ErrNoRows) {
		r.Executor, r.Mode = "local", "query"
		if kind == "task" {
			r.Executor, r.Mode = "auto", ""
		}
	} else if err != nil {
		return SourceRoute{}, err
	} else if err = json.Unmarshal([]byte(fields), &r.Fields); err != nil {
		return SourceRoute{}, err
	}
	return r, r.validate()
}

func saveSourceRoute(tx *sql.Tx, r SourceRoute) error {
	if err := r.validate(); err != nil {
		return err
	}
	if r.Kind == "mail" {
		var linked bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM mail_control WHERE account=? AND grant_side=0)", r.ID).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return errors.New("сначала верните управление почтой на компьютер")
		}
	}
	// Проверка и запись в одной транзакции. Уже начатую попытку
	// нельзя передать другому исполнителю даже через общий экран.
	if r.Kind == "task" {
		var editable bool
		if err := tx.QueryRow("SELECT root=0 AND system='' AND origin='' AND single_attempt='' FROM tasks WHERE id=?", r.ID).Scan(&editable); err != nil {
			return err
		}
		if !editable {
			return errors.New("нельзя менять исполнителя этого поручения")
		}
	}
	if fp, remote := strings.CutPrefix(r.Executor, "agent:"); remote {
		var trusted bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM agents WHERE fingerprint=? AND fingerprint<>'' AND state=? AND role IN ('','житель'))", fp, AgentOK).Scan(&trusted); err != nil {
			return err
		}
		if !trusted {
			return errors.New("устройство недоступно или отозвано")
		}
	}
	fields, err := json.Marshal(r.Fields)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO source_routes(kind,resource,executor,mode,fields) VALUES(?,?,?,?,?)
 ON CONFLICT(kind,resource) DO UPDATE SET executor=excluded.executor,mode=excluded.mode,fields=excluded.fields`, r.Kind, r.ID, r.Executor, r.Mode, string(fields))
	return err
}

func (s *Store) SetSourceRoute(r SourceRoute) error {
	if err := s.validateSourceExecutor(r.Executor); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = saveSourceRoute(tx, r); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if r.Kind == "task" {
		s.touch(ScreenTasks)
	} else {
		s.touch(ScreenIntegrations, "settings:devices")
	}
	return nil
}

// Недоступность или отзыв удалённого агента не передаёт его права этому процессу.
func (s *Store) CanRunSource(kind, id string) (bool, error) {
	if kind == "mail" {
		if paused, err := s.MailReturnPaused(id); paused || err != nil {
			return false, err
		}
	}
	r, err := s.SourceRoute(kind, id)
	if err != nil {
		return false, err
	}
	return r.Executor == "local" || r.Executor == "auto" || r.Executor == "server" && !s.sourceDesk.Load(), nil
}
