package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// План хранит только параметры выдачи. Единственный источник состояния — assignment_steps.
const executorPlanSchema = `CREATE TABLE IF NOT EXISTS assignment_executor_plan (
 assignment INTEGER PRIMARY KEY REFERENCES assignment_executor(assignment) ON DELETE CASCADE,
 original TEXT NOT NULL, build TEXT NOT NULL
)`

type ExecutorPlan struct {
	Build  string         `json:"build,omitempty"`
	Budget int            `json:"budget,omitempty"`
	Nodes  []ExecutorNode `json:"nodes,omitempty"`
}
type ExecutorNode struct {
	Role        string   `json:"role"`
	Model       string   `json:"model,omitempty"`
	After       []int    `json:"after,omitempty"`
	Component   string   `json:"component,omitempty"`
	Screens     []string `json:"screens,omitempty"`
	Test        string   `json:"test,omitempty"`
	Scenario    string   `json:"scenario,omitempty"`
	Requirement string   `json:"requirement,omitempty"`
	Decision    string   `json:"decision,omitempty"`
}

func (n ExecutorNode) RoleLabel() string {
	switch n.Role {
	case "design":
		return "Дизайн"
	case "implement":
		return "Разработка"
	case "review":
		return "Ревью"
	case "fix":
		return "Исправление"
	case "test":
		return "Проверка"
	}
	return ""
}
func (n ExecutorNode) UI() bool { return n.Component != "" || len(n.Screens) > 0 }

func planText(s string) bool {
	return len(s) <= 192 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func normalizePlan(r ExecutorRequest) (ExecutorPlan, error) {
	p := r.Plan
	bad := errors.New("проверьте сборку, роли, зависимости и лимит ходов")
	if !planText(p.Build) || p.Budget < 0 || p.Budget > 0 && (p.Budget < len(r.Checks) || r.MaxTurns > 0 && p.Budget > r.MaxTurns) {
		return p, bad
	}
	if p.Budget == 0 {
		p.Budget = r.MaxTurns
	}
	if len(p.Nodes) == 0 {
		for i := range r.Checks {
			n := ExecutorNode{Role: "test"}
			if i > 0 {
				n.After = []int{i}
			}
			p.Nodes = append(p.Nodes, n)
		}
	}
	if len(p.Nodes) != len(r.Checks) {
		return p, bad
	}
	for i, n := range p.Nodes {
		if n.RoleLabel() == "" || len(n.Screens) > 32 || len(n.After) > i {
			return p, bad
		}
		for _, s := range []string{n.Model, n.Component, n.Test, n.Scenario, n.Requirement, n.Decision} {
			if !planText(s) {
				return p, bad
			}
		}
		for _, s := range n.Screens {
			if s == "" || !planText(s) {
				return p, bad
			}
		}
		for j, x := range n.After {
			if x < 1 || x > i || slices.Contains(n.After[:j], x) {
				return p, bad
			}
		}
	}
	return p, nil
}

type planReader interface{ QueryRow(string, ...any) *sql.Row }

func readExecutorPlan(db planReader, id int64) (ExecutorPlan, string, error) {
	var p ExecutorPlan
	var raw, build string
	err := db.QueryRow("SELECT original,build FROM assignment_executor_plan WHERE assignment=?", id).Scan(&raw, &build)
	if errors.Is(err, sql.ErrNoRows) {
		return p, "", nil
	}
	if err != nil {
		return p, "", err
	}
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return p, "", err
	}
	p.Build = build
	return p, raw, nil
}
func (s *Store) ExecutorPlan(id int64) (ExecutorPlan, error) {
	p, _, err := readExecutorPlan(s.db, id)
	return p, err
}

func (p ExecutorPlan) Blockers(steps []AssignStep, i int) []int {
	var list []int
	if i >= len(p.Nodes) {
		return nil
	}
	for _, d := range p.Nodes[i].After {
		if d < 1 || d > len(steps) || steps[d-1].State != StepDone {
			list = append(list, d)
		}
	}
	return list
}

// ErrExecutorRevision сообщает клиенту, что повторять старую команду нельзя.
var ErrExecutorRevision = errors.New("поручение изменилось или недоступно, обновите список и проверьте сборку")

// Менять сборку можно только по актуальной ревизии. Приостановка и сброс
// доказательств атомарны. Бюджет и авторство от смены сборки не меняются.
func (s *Store) ChangeExecutorBuild(ctx context.Context, id, rev int64, build string) error {
	if id < 1 || rev < 1 || build == "" || !planText(build) {
		return errExec
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("UPDATE assignment_executor SET revision=revision+1,holder='' WHERE assignment=? AND revision=?", id, rev)
	if err != nil {
		return err
	}
	count, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrExecutorRevision
	}
	p, _, err := readExecutorPlan(tx, id)
	if err != nil {
		return err
	}
	if p.Build == build || len(p.Nodes) == 0 {
		return errExec
	}
	var turns int
	var state string
	if err = tx.QueryRow("SELECT turns,state FROM assignments WHERE id=?", id).Scan(&turns, &state); err != nil {
		return err
	}
	if state == ExecCancelled || p.Budget > 0 && turns >= p.Budget {
		return errExec
	}
	reset := make([]bool, len(p.Nodes))
	for i, n := range p.Nodes {
		reset[i] = n.BuildDependent()
		for _, d := range n.After {
			reset[i] = reset[i] || reset[d-1]
		}
	}
	if !slices.Contains(reset, true) {
		return errors.New("в плане нет проверок сборки")
	}
	for i, v := range reset {
		if !v {
			continue
		}
		if _, err = tx.Exec("UPDATE assignment_steps SET state=?,result='',done_at='' WHERE assignment=? AND n=?", StepTodo, id, i+1); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("UPDATE assignment_executor_plan SET build=? WHERE assignment=?", build, id); err != nil {
		return err
	}
	reason := fmt.Sprintf("Сборка %s изменилась. Подтвердите повторную проверку.", build)
	if _, err = tx.Exec("UPDATE assignments SET state=?,question=?,updated=?,closed='',step_tries=0 WHERE id=?", ExecPaused, reason, time.Now().UTC().Format(time.RFC3339), id); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		s.touch(ScreenTasks)
	}
	return err
}

func (p ExecutorPlan) Brief(i int) string {
	n := p.Nodes[i]
	lines := []string{fmt.Sprintf("Шаг %d. Роль — %s", i+1, n.RoleLabel())}
	for _, f := range [][2]string{{"Модель", n.Model}, {"Сборка", p.Build}, {"Требование", n.Requirement}, {"Решение", n.Decision}, {"Компонент", n.Component}, {"Экраны", strings.Join(n.Screens, ", ")}, {"Сценарий", n.Scenario}, {"Тест", n.Test}} {
		if f[1] != "" {
			lines = append(lines, f[0]+" — "+f[1])
		}
	}
	if n.UI() {
		lines = append(lines, "UI/UX v5.0. Проверьте доступность действия на телефоне и ПК, фокус, размеры и перекрытия. Укажите экран, ширину и свидетельство. Без выполненной проверки верните ask или fail.")
	}
	return strings.Join(lines, ". ")
}

func (n ExecutorNode) BuildDependent() bool {
	return n.Role == "test" || n.Role == "review" || n.Test != "" || n.Scenario != "" || n.UI()
}
