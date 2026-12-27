package store

import (
	"errors"
	"strconv"
	"testing"
)

func TestWorkspaceSourcesSkillsAnswersAndResults(t *testing.T) {
	s := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var key string
	check(s.InitWorkspaceOwner(func(v string) error { key = v; return nil }))
	owner, ok := s.TokenByValue(key)
	if !ok {
		t.Fatal("нет владельца")
	}
	m, err := s.WorkspaceSelf(owner)
	check(err)
	exec := func(q string, args ...any) string {
		t.Helper()
		r, e := s.db.Exec(q, args...)
		check(e)
		id, e := r.LastInsertId()
		check(e)
		return strconv.FormatInt(id, 10)
	}
	chat := exec("INSERT INTO chats(title) VALUES ('План')")
	answer := exec("INSERT INTO chat_msgs(chat_id,role,content) VALUES (?,'assistant','Ответ')", chat)
	user := exec("INSERT INTO chat_msgs(chat_id,role,content) VALUES (?,'user','Запрос')", chat)
	exec("INSERT INTO skills(name,title,text,created) VALUES ('demo','Обзор','Проверить',CURRENT_TIMESTAMP)")
	result := exec("INSERT INTO tasks(title,schedule,last_result) VALUES ('Задача','daily','Готово')")
	inspect := func(r WorkspaceRef) WorkspaceLineage {
		t.Helper()
		l, e := s.WorkspaceSources(owner, m.Workspace, r)
		check(e)
		return l
	}
	current := func(kind, key string) WorkspaceRef {
		t.Helper()
		return inspect(WorkspaceRef{Kind: kind, Key: key}).Resource
	}
	a, k, r := current("answer", answer), current("skill", "demo"), current("result", result)
	if _, err := s.WorkspaceSources(owner, m.Workspace, WorkspaceRef{Kind: "answer", Key: user}); !errors.Is(err, ErrWorkspaceAccess) {
		t.Fatal("запрос пользователя выдан за ответ")
	}
	bind := func(to, from WorkspaceRef) error {
		return s.BindWorkspaceSources(owner, m.Workspace, to, []WorkspaceRef{from})
	}
	check(bind(a, k))
	check(bind(r, a))
	if !errors.Is(bind(k, r), ErrWorkspaceAccess) {
		t.Fatal("пропущен цикл")
	}
	l := inspect(a)
	if len(l.Sources) != 1 || l.Sources[0] != k || len(l.Dependents) != 1 || l.Dependents[0] != r {
		t.Fatal("потеряны прямые или обратные связи")
	}
	exec("UPDATE skills SET text='Новая инструкция' WHERE name='demo'")
	exec("UPDATE tasks SET last_result='Другой результат' WHERE id=?", result)
	exec("UPDATE chat_msgs SET content='Новый ответ' WHERE id=?", answer)
	for _, old := range []WorkspaceRef{k, a, r} {
		next := current(old.Kind, old.Key)
		l := inspect(next)
		if old == next || len(l.Dependents)+len(l.Sources) != 0 {
			t.Fatalf("новая версия унаследовала прежние связи %s", old.Kind)
		}
		if !errors.Is(bind(current("result", result), old), ErrWorkspaceAccess) {
			t.Fatalf("принята устаревшая ссылка %s", old.Kind)
		}
	}
	if old := inspect(a); len(old.Sources) != 1 || old.Sources[0] != k || len(old.Dependents) != 1 || old.Dependents[0] != r {
		t.Fatal("потеряна история старых версий")
	}
}
