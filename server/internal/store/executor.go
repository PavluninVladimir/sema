package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Состояния выделены, чтобы планировщик обычных чатов не начал тот же шаг.
const (
	ExecReady     = "executor_ready"
	ExecBusy      = "executor_busy"
	ExecPaused    = "executor_paused"
	ExecWaiting   = "executor_waiting"
	ExecDone      = "executor_done"
	ExecCancelled = "executor_cancelled"
)

const executorSchema = `CREATE TABLE IF NOT EXISTS assignment_executor (
 assignment INTEGER PRIMARY KEY REFERENCES assignments(id) ON DELETE CASCADE,
 station TEXT NOT NULL, project TEXT NOT NULL, client TEXT NOT NULL,
 request TEXT NOT NULL, holder TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 1,
 UNIQUE(station,project,client,request)
)`

type ExecutorScope struct{ Station, Project, Client string }

type ExecutorRequest struct {
	Plan      ExecutorPlan `json:"plan,omitempty"`
	Session   string       `json:"session"`
	Confirm   bool         `json:"-"`
	MaxTurns  int          `json:"-"`
	MaxTries  int          `json:"-"`
	Path      string       `json:"path"`
	Client    string       `json:"client"`
	Operation string       `json:"operation"`
	Request   string       `json:"request,omitempty"`
	Goal      string       `json:"goal,omitempty"`
	Checks    []string     `json:"checks,omitempty"`
	ID        int64        `json:"id,omitempty"`
	Revision  int64        `json:"revision,omitempty"`
	Result    string       `json:"result,omitempty"`
	Evidence  string       `json:"evidence,omitempty"`
}

type ExecutorStatus struct {
	Brief     string       `json:"brief,omitempty"`
	Plan      ExecutorPlan `json:"plan"`
	Current   int          `json:"current,omitempty"`
	Remaining int          `json:"remaining"`
	ID        int64        `json:"id"`
	Revision  int64        `json:"revision"`
	State     string       `json:"state"`
	Goal      string       `json:"goal"`
	Checks    []AssignStep `json:"checks"`
	Next      string       `json:"next,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	Turns     int          `json:"turns,omitempty"`
	Run       bool         `json:"run"`
}

var errExec = errors.New("поручение недоступно или уже изменилось, запросите его состояние")

func (s *Store) Executor(ctx context.Context, scope ExecutorScope, req ExecutorRequest) (ExecutorStatus, error) {
	var out ExecutorStatus
	if scope.Station == "" || scope.Client == "" || scope.Project == "" {
		return out, errExec
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339)
	id := req.ID
	var original []byte
	var created bool
	if req.Operation == "create" {
		if req.Request == "" || req.Goal == "" || len(req.Checks) == 0 || id != 0 {
			return out, errExec
		}
		p, e := normalizePlan(req)
		if e != nil {
			return out, e
		}
		original, e = json.Marshal(p)
		if e != nil {
			return out, e
		}
		// Сначала берём право записи, затем ищем уже обработанную команду.
		if _, err = tx.Exec("UPDATE assignment_executor SET revision=revision WHERE 0"); err != nil {
			return out, err
		}
		err = tx.QueryRow("SELECT assignment FROM assignment_executor WHERE station=? AND project=? AND client=? AND request=?", scope.Station, scope.Project, scope.Client, req.Request).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			state := ExecReady
			if req.Confirm {
				state = ExecWaiting
			}
			id, err = insertAssignment(tx, &Assignment{Goal: req.Goal, State: state}, req.Checks, now)
			if err != nil {
				return out, err
			}
			_, err = tx.Exec("INSERT INTO assignment_executor(assignment,station,project,client,request) VALUES(?,?,?,?,?)", id, scope.Station, scope.Project, scope.Client, req.Request)
			if err == nil {
				_, err = tx.Exec("INSERT INTO assignment_executor_plan(assignment,original,build) VALUES(?,?,?)", id, string(original), p.Build)
				created = true
			}
		}
		if err != nil {
			return out, err
		}
	}
	if id < 1 {
		return out, errExec
	}
	if req.Operation != "create" && req.Operation != "status" {
		// Только один из двух клиентов сможет забрать данную версию шага.
		r, e := tx.Exec("UPDATE assignment_executor SET revision=revision+1 WHERE assignment=? AND revision=? AND station=? AND project=? AND client=?", id, req.Revision, scope.Station, scope.Project, scope.Client)
		if e != nil {
			return out, e
		}
		if n, e := r.RowsAffected(); e != nil || n != 1 {
			return out, errExec
		}
	}
	var tries int
	var holder string
	if err = tx.QueryRow(`SELECT a.id,e.revision,a.goal,a.state,a.question,a.step_tries,a.turns,e.holder FROM assignments a JOIN assignment_executor e ON e.assignment=a.id
 WHERE a.id=? AND e.station=? AND e.project=? AND e.client=?`, id, scope.Station, scope.Project, scope.Client).Scan(&out.ID, &out.Revision, &out.Goal, &out.State, &out.Reason, &tries, &out.Turns, &holder); err != nil {
		return out, errExec
	}
	var raw string
	out.Plan, raw, err = readExecutorPlan(tx, id)
	if err != nil {
		return out, err
	}
	if req.Operation == "create" && !created && raw != "" && raw != string(original) {
		return out, errExec
	}
	budget := out.Plan.Budget
	if req.MaxTurns > 0 && (budget == 0 || req.MaxTurns < budget) {
		budget = req.MaxTurns
	}
	rows, err := tx.Query("SELECT n,text,state,result,done_at FROM assignment_steps WHERE assignment=? ORDER BY n", id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	current := -1
	for rows.Next() {
		var step AssignStep
		if err = rows.Scan(&step.N, &step.Text, &step.State, &step.Result, &step.DoneAt); err != nil {
			return out, err
		}
		if step.State != StepTodo && step.State != StepDone || step.N != len(out.Checks)+1 || step.State == StepDone && step.Result == "" {
			return out, errExec
		}
		if current < 0 && step.State == StepTodo {
			current = len(out.Checks)
		}
		out.Checks = append(out.Checks, step)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if raw != "" && len(out.Plan.Nodes) != len(out.Checks) {
		return out, errExec
	}
	if req.Operation == "create" {
		if raw == "" && (req.Plan.Build != "" || len(req.Plan.Nodes) > 0 || req.Plan.Budget != 0) || out.Goal != req.Goal || len(req.Checks) != len(out.Checks) {
			return out, errExec
		}
		for i, q := range req.Checks {
			if q != out.Checks[i].Text {
				return out, errExec
			}
		}
	}
	if req.Operation != "create" && req.Operation != "status" {
		if current < 0 || len(out.Plan.Blockers(out.Checks, current)) != 0 {
			return out, errExec
		}
		step := &out.Checks[current]
		switch req.Operation {
		case "claim":
			if out.State != ExecReady || req.Session == "" {
				return out, errExec
			}
			if budget > 0 && out.Turns >= budget {
				out.State, out.Reason = ExecPaused, "Лимит ходов исчерпан. Проверьте результаты перед новым поручением."
				break
			}
			out.Turns++
			holder = req.Session
			out.State = ExecBusy
			out.Run = true
		case "pass", "fail", "ask", "pause":
			if out.State != ExecBusy || holder == "" || holder != req.Session || strings.TrimSpace(req.Result) == "" {
				return out, errExec
			}
			holder = ""
			out.Reason = req.Result
			if req.Operation == "ask" {
				out.State = ExecWaiting
				break
			}
			if req.Operation == "pause" {
				out.State = ExecPaused
				break
			}
			if strings.TrimSpace(req.Evidence) == "" {
				return out, errors.New("нужны результат и подтверждение проверки")
			}
			previous := step.Result
			step.Result = req.Result + " · " + req.Evidence
			out.State = ExecReady
			if req.Operation == "pass" {
				tries = 0
				step.State = StepDone
				step.DoneAt = now
				out.Reason = ""
				current++
				if current == len(out.Checks) {
					out.State = ExecDone
				}
			} else {
				tries++
				out.Reason = "Исправить и проверить повторно. " + step.Result
				if tries > 1 && previous == step.Result {
					out.State, out.Reason = ExecWaiting, "Нет прогресса. Повторился результат проверки. "+step.Result
				} else if req.MaxTries > 0 && tries >= req.MaxTries {
					out.State = ExecWaiting
					out.Reason = "Достигнут предел попыток. " + step.Result
				}
			}
			if _, err = tx.Exec("UPDATE assignment_steps SET state=?,result=?,done_at=? WHERE assignment=? AND n=?", step.State, step.Result, step.DoneAt, id, step.N); err != nil {
				return out, err
			}
		default:
			return out, errExec
		}
		if out.State == ExecReady && budget > 0 && out.Turns >= budget {
			out.State, out.Reason = ExecPaused, strings.TrimSpace("Лимит ходов исчерпан. "+out.Reason)
		}
		closed := ""
		if out.State == ExecDone {
			closed = now
		}
		if _, err = tx.Exec("UPDATE assignment_executor SET holder=? WHERE assignment=?", holder, id); err != nil {
			return out, err
		}
		if _, err = tx.Exec("UPDATE assignments SET state=?,question=?,updated=?,closed=?,step_tries=?,turns=? WHERE id=?", out.State, out.Reason, now, closed, tries, out.Turns, id); err != nil {
			return out, err
		}
	}
	out.Remaining = max(0, budget-out.Turns)
	if current >= 0 && current < len(out.Checks) {
		out.Current = current + 1
	}
	if out.Current > 0 && (out.State == ExecReady || out.Run) {
		out.Next = out.Checks[current].Text
		if current < len(out.Plan.Nodes) {
			out.Brief = out.Plan.Brief(current)
		}
		if out.Reason != "" {
			out.Next = out.Reason + " · " + out.Next
		}
	}
	if err = tx.Commit(); err != nil {
		return ExecutorStatus{}, err
	}
	if req.Operation != "status" {
		s.touch(ScreenTasks)
	}
	return out, nil
}

// ControlExecutor доступен только на стороне владельца. Старый ход утрачивает силу
// даже после остановки с немедленным возобновлением.
func (s *Store) ControlExecutor(ctx context.Context, id int64, prior, action string) error {
	if action == "resume" {
		if _, _, managed := s.ManagedBinding(id); managed {
			return errExec
		}
	}
	return s.controlExecutor(ctx, id, prior, action, "", 0)
}

func (s *Store) controlExecutor(ctx context.Context, id int64, prior, action, answer string, revision int64) error {
	var state, reason string
	switch {
	case action == "pause" && (prior == ExecReady || prior == ExecBusy || prior == ExecWaiting):
		state, reason = ExecPaused, "Остановлено владельцем"
	case action == "resume" && (prior == ExecPaused || prior == ExecWaiting):
		state = ExecReady
		if answer != "" {
			reason = "Ответ владельца. " + answer
		}
	case action == "cancel" && (prior == ExecReady || prior == ExecBusy || prior == ExecPaused || prior == ExecWaiting):
		state, reason = ExecCancelled, "Отменено владельцем"
	default:
		return errExec
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339)
	closed := ""
	if state == ExecCancelled {
		closed = now
	}
	r, err := tx.Exec("UPDATE assignments SET state=?,question=?,updated=?,closed=?,step_tries=0 WHERE id=? AND state=? AND (? OR question='')", state, reason, now, closed, id, prior, action != "resume" || prior != ExecWaiting || revision > 0 && strings.TrimSpace(answer) != "")
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errExec
	}
	if action == "resume" {
		plan, _, e := readExecutorPlan(tx, id)
		if e != nil {
			return e
		}
		var turns int
		if e = tx.QueryRow("SELECT turns FROM assignments WHERE id=?", id).Scan(&turns); e != nil {
			return e
		}
		if plan.Budget > 0 && turns >= plan.Budget {
			return errors.New("лимит ходов исчерпан")
		}
	}
	r, err = tx.Exec("UPDATE assignment_executor SET holder='',revision=revision+1 WHERE assignment=? AND (?=0 OR revision=?)", id, revision, revision)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errExec
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.touch(ScreenTasks)
	return nil
}

func (s *Store) ExecutorLabel(id int64) string {
	var client, project string
	if err := s.db.QueryRow("SELECT client,project FROM assignment_executor WHERE assignment=?", id).Scan(&client, &project); err != nil {
		return "Внешний исполнитель"
	}
	if strings.HasPrefix(project, "managed/") {
		return fmt.Sprintf("%s · управляемый сеанс · №%d", client, id)
	}
	return fmt.Sprintf("%s · №%d", client, id)
}
