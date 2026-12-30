package store

import (
	"errors"
	"strconv"
	"strings"
)

// Отдельные связи позволяют сохранить файл в проекте и после удаления письма.
// Удаление связи или проекта никогда не затрагивает оригиналы.
func (s *Store) migrateMailProjects() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS project_mail (
 project TEXT NOT NULL, message_id INTEGER NOT NULL, PRIMARY KEY(project,message_id));
CREATE TABLE IF NOT EXISTS project_files (
 project TEXT NOT NULL, file_id INTEGER NOT NULL, PRIMARY KEY(project,file_id));
CREATE INDEX IF NOT EXISTS project_mail_message ON project_mail(message_id);
CREATE INDEX IF NOT EXISTS project_files_file ON project_files(file_id);
CREATE INDEX IF NOT EXISTS mail_file_sources ON file_sources(ref,file_id) WHERE kind='mail';
CREATE TRIGGER IF NOT EXISTS project_mail_removed AFTER DELETE ON messages BEGIN
 DELETE FROM project_mail WHERE message_id=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS project_file_removed AFTER DELETE ON attachments BEGIN
 DELETE FROM project_files WHERE file_id=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS project_materials_removed AFTER DELETE ON personal_projects BEGIN
 DELETE FROM project_mail WHERE project=OLD.id;
 DELETE FROM project_files WHERE project=OLD.id;
END;`)
	return err
}

var ErrMailProjectChanged = errors.New("Письмо, вложение или проект изменились. Откройте письмо заново.")

// У общего файла исходное письмо может отличаться от открытого.
// Проверяем именно те же источники при показе формы и при сохранении.
const mailFileMatch = `(a.message_id=? OR a.id IN (SELECT file_id FROM file_sources WHERE kind='mail' AND ref=?))`

type MailProjectFile struct {
	ID       int64
	Name     string
	Projects []string
}

// MailProjectFiles возвращает только подписи, без тела, пути и извлечённого текста.
func (s *Store) MailProjectFiles(message int64) ([]MailProjectFile, error) {
	rows, err := s.db.Query(`SELECT a.id,a.filename,COALESCE(p.project,'')
 FROM attachments a LEFT JOIN project_files p ON p.file_id=a.id WHERE `+mailFileMatch+` ORDER BY a.id,p.project`, message, strconv.FormatInt(message, 10))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []MailProjectFile
	for rows.Next() {
		var f MailProjectFile
		var project string
		if err := rows.Scan(&f.ID, &f.Name, &project); err != nil {
			return nil, err
		}
		if len(files) == 0 || files[len(files)-1].ID != f.ID {
			files = append(files, f)
		}
		if project != "" {
			p := &files[len(files)-1]
			p.Projects = append(p.Projects, project)
		}
	}
	return files, rows.Err()
}

func (s *Store) MailProjectNames(messages []*Message) (map[int64][]string, error) {
	out := make(map[int64][]string)
	if len(messages) == 0 {
		return out, nil
	}
	args := make([]any, len(messages))
	for i, m := range messages {
		args[i] = m.ID
	}
	rows, err := s.db.Query(`SELECT l.message_id,p.name FROM project_mail l JOIN personal_projects p ON l.project=p.id WHERE l.message_id IN (?`+strings.Repeat(",?", len(messages)-1)+`) ORDER BY p.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

func (s *Store) LinkMailProject(project string, message int64, files []int64) error {
	return s.LinkMailSelection(project, message, true, files)
}

func (s *Store) LinkMailSelection(project string, message int64, includeMail bool, files []int64) error {
	if !includeMail && len(files) == 0 {
		return errors.New("Выберите письмо или хотя бы одно вложение.")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?) AND EXISTS(
 SELECT 1 FROM messages WHERE id=? AND direction<>'out' AND status IN (?,?,?))`, project, message, StatusInboxOK, StatusHam, StatusPending).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrMailProjectChanged
	}
	if includeMail {
		if _, err = tx.Exec("INSERT OR IGNORE INTO project_mail(project,message_id) VALUES(?,?)", project, message); err != nil {
			return err
		}
	}
	for _, id := range files {
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM attachments a WHERE a.id=? AND `+mailFileMatch+`)`, id, message, strconv.FormatInt(message, 10)).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrMailProjectChanged
		}
		if _, err = tx.Exec("INSERT OR IGNORE INTO project_files(project,file_id) VALUES(?,?)", project, id); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.touch(ScreenInbox, ScreenTasks, "tasks:personal")
	return nil
}

type ProjectMaterial struct {
	ID                  int64
	Kind, Name, Account string
}

func (s *Store) ProjectMaterials(project string) ([]ProjectMaterial, error) {
	rows, err := s.db.Query(`SELECT m.id,'mail',m.subject,m.account FROM project_mail l JOIN messages m ON m.id=l.message_id WHERE l.project=?
 UNION ALL SELECT a.id,'file',a.filename,'' FROM project_files f JOIN attachments a ON a.id=f.file_id WHERE f.project=?
 ORDER BY 2 DESC,1 DESC`, project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectMaterial
	for rows.Next() {
		var m ProjectMaterial
		if err = rows.Scan(&m.ID, &m.Kind, &m.Name, &m.Account); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UnlinkProjectMaterial(project, kind string, id int64) error {
	var q string
	switch kind {
	case "mail":
		q = "DELETE FROM project_mail WHERE project=? AND message_id=?"
	case "file":
		q = "DELETE FROM project_files WHERE project=? AND file_id=?"
	default:
		return ErrMailProjectChanged
	}
	if _, err := s.db.Exec(q, project, id); err != nil {
		return err
	}
	s.touch(ScreenInbox, ScreenTasks, "tasks:personal")
	return nil
}
