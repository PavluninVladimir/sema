package store

import (
	"database/sql"
	"strings"
)

type ProjectDocument struct {
	FromMail       bool
	ID, Size, Mail int64
	Name, Subject  string
	Indexed        bool
}

const documentFromMail = "(a.message_id>0 OR EXISTS (SELECT 1 FROM file_sources src WHERE src.file_id=a.id AND src.kind='mail'))"
const officeDocuments = "(lower(a.filename) GLOB '*.pdf' OR lower(a.filename) GLOB '*.docx' OR lower(a.filename) GLOB '*.xlsx')"

func (s *Store) DocumentCounts(project string) (name string, total, indexed int, err error) {
	err = s.db.QueryRow(`SELECT p.name,count(a.id),count(nullif(trim(a.extracted),''))
 FROM personal_projects p LEFT JOIN project_files f ON f.project=p.id
 LEFT JOIN attachments a ON a.id=f.file_id AND `+officeDocuments+` WHERE p.id=? GROUP BY p.id`, project).Scan(&name, &total, &indexed)
	return
}

// Индекс источников учитывает и старую связь письма, и общие вложения после слияния.
// Для перехода показывается только письмо, связанное с этим же проектом.
func (s *Store) ProjectDocuments(project, mode string, before int64) ([]ProjectDocument, error) {
	filter := ""
	switch mode {
	case "mail":
		filter = " AND " + documentFromMail
	case "ready":
		filter = " AND trim(a.extracted)<>''"
	case "pending":
		filter = " AND trim(a.extracted)=''"
	case "choose", "linked", "":
	default:
		return nil, ErrWorkAccess
	}
	rows, err := s.db.Query(`SELECT a.id,a.filename,a.size,trim(a.extracted)<>'',coalesce(m.id,0),coalesce(m.subject,''),`+documentFromMail+`
 FROM attachments a LEFT JOIN messages m ON m.id=(SELECT max(pm.message_id) FROM project_mail pm
 WHERE pm.project=? AND (pm.message_id=a.message_id OR EXISTS (SELECT 1 FROM file_sources fs WHERE fs.file_id=a.id AND fs.kind='mail' AND fs.ref=CAST(pm.message_id AS TEXT))))
 WHERE (?=0 OR a.id<?) AND `+officeDocuments+`
 AND EXISTS(SELECT 1 FROM personal_projects WHERE id=?)
 AND EXISTS(SELECT 1 FROM project_files p WHERE p.project=? AND p.file_id=a.id)=?`+filter+`
 ORDER BY a.id DESC LIMIT 21`, project, before, before, project, project, mode != "choose")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectDocument
	for rows.Next() {
		var d ProjectDocument
		if err := rows.Scan(&d.ID, &d.Name, &d.Size, &d.Indexed, &d.Mail, &d.Subject, &d.FromMail); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) IndexProjectDocument(project string, a *Attachment, text string) error {
	if project == "" || a == nil || strings.TrimSpace(text) == "" {
		return ErrWorkAccess
	}
	err := s.workTx(func(tx *sql.Tx) error {
		var same bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM personal_projects WHERE id=?) AND EXISTS(
 SELECT 1 FROM attachments WHERE id=? AND sha256=? AND filename=?)`, project, a.ID, a.SHA256, a.Filename).Scan(&same); err != nil {
			return err
		}
		if !same {
			return ErrWorkAccess
		}
		// Повторное чтение не затирает уточнённый текст, классификацию или суммы.
		if _, err := tx.Exec("UPDATE attachments SET extracted=? WHERE id=? AND trim(extracted)=''", text, a.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO project_files(project,file_id) VALUES(?,?)", project, a.ID); err != nil {
			return err
		}
		// Старые файлы могут ещё ожидать фоновой индексации.
		for _, source := range coreSources {
			if source.source == "files" {
				_, err := tx.Exec(source.project("m.id=?"), a.ID)
				return err
			}
		}
		return ErrWorkAccess
	})
	if err == nil {
		s.touch(ScreenFiles, ScreenTasks, "tasks:personal")
	}
	return err
}

// Ответ и все его цитаты недействительны при отзыве хотя бы одного источника.
func (s *Store) ProjectEvidenceCurrent(project string, items []CoreItem) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	for _, item := range items {
		var ok bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM core_items i JOIN project_files p ON p.file_id=CAST(i.ref AS INTEGER)
 JOIN personal_projects pp ON pp.id=p.project JOIN attachments a ON a.id=p.file_id
 WHERE i.source='files' AND i.id=? AND i.revision=? AND p.project=? AND i.ref=?)`, item.ID, item.Revision, project, item.Ref).Scan(&ok)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}
