package store

import (
	"errors"
	"strings"
	"time"
)

// PersonalTask принадлежит владельцу этой базы. Движок расписаний читает
// только tasks и не получает текст личных дел в качестве инструкций.
type PersonalTask struct {
	ID, Title, Due, Project string
	Started                 bool
	Done                    bool
	Version                 int64
}

var ErrPersonalTaskChanged = errors.New("Дело уже изменено или удалено. Откройте список заново.")

func (s *Store) PersonalTasks(done bool) ([]PersonalTask, error) {
	rows, err := s.db.Query(`SELECT id,title,due,done,version,project,started FROM personal_tasks
 WHERE done=? ORDER BY due='',due, rowid DESC`, done)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []PersonalTask
	for rows.Next() {
		var t PersonalTask
		if err := rows.Scan(&t.ID, &t.Title, &t.Due, &t.Done, &t.Version, &t.Project, &t.Started); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) PersonalTask(id string) (PersonalTask, error) {
	var t PersonalTask
	err := s.db.QueryRow("SELECT id,title,due,done,version,project,started FROM personal_tasks WHERE id=?", id).Scan(&t.ID, &t.Title, &t.Due, &t.Done, &t.Version, &t.Project, &t.Started)
	return t, err
}

// У новой формы один идентификатор на все повторы отправки. Правка,
// завершение и удаление проверяют версию атомарно в запросе.
func (s *Store) SavePersonalTask(t PersonalTask) error {
	t.Title = strings.TrimSpace(t.Title)
	if t.Title == "" {
		return errors.New("Введите название дела.")
	}
	if t.ID == "" || t.Version < 0 {
		return ErrPersonalTaskChanged
	}
	if t.Due != "" {
		if _, err := time.Parse(time.DateOnly, t.Due); err != nil {
			return errors.New("Укажите дату в формате ГГГГ-ММ-ДД или оставьте срок пустым.")
		}
	}
	if t.Project != "" {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM personal_projects WHERE id=?", t.Project).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errors.New("Проект не найден. Выберите другой проект.")
		}
	}
	if t.Version == 0 {
		res, err := s.db.Exec("INSERT INTO personal_tasks(id,title,due,project,started,done) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", t.ID, t.Title, t.Due, t.Project, t.Started, t.Done)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n > 0 {
			return err
		}
		current, err := s.PersonalTask(t.ID)
		if err == nil && current.Version == 1 && current.Title == t.Title && current.Due == t.Due && current.Project == t.Project && current.Started == t.Started && current.Done == t.Done {
			return nil
		}
		return ErrPersonalTaskChanged
	}
	res, err := s.db.Exec("UPDATE personal_tasks SET title=?,due=?,done=?,project=?,started=?,version=version+1 WHERE id=? AND version=?", t.Title, t.Due, t.Done, t.Project, t.Started, t.ID, t.Version)
	if err != nil {
		return err
	}
	return personalTaskResult(res.RowsAffected())
}

func (s *Store) DeletePersonalTask(id string, version int64) error {
	res, err := s.db.Exec("DELETE FROM personal_tasks WHERE id=? AND version=?", id, version)
	if err != nil {
		return err
	}
	return personalTaskResult(res.RowsAffected())
}

func personalTaskResult(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrPersonalTaskChanged
	}
	return nil
}

type PersonalProject struct{ ID, Name string }

func (s *Store) CreatePersonalProject(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return errors.New("Укажите название проекта от 1 до 80 символов.")
	}
	res, err := s.db.Exec("INSERT INTO personal_projects(id,name) VALUES(?,?) ON CONFLICT DO NOTHING", id, name)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	var old string
	if err := s.db.QueryRow("SELECT name FROM personal_projects WHERE id=?", id).Scan(&old); err == nil && old == name {
		return nil
	}
	return errors.New("Проект с таким названием уже есть. Выберите другое название.")
}

func (s *Store) PersonalProjects() ([]PersonalProject, error) {
	rows, err := s.db.Query("SELECT id,name FROM personal_projects ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []PersonalProject
	for rows.Next() {
		var p PersonalProject
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}
