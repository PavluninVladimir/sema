package store

import (
	"database/sql"
	"errors"
)

type AssignmentCall struct {
	Assignment int64
	Step       int
	StepText   string
	Number     string
	Purpose    string
}

var errAssignmentCallChanged = errors.New("шаг поручения или состояние звонка изменились")

func (s *Store) ScheduleAssignmentCall(call AssignmentCall) error {
	result, err := s.db.Exec(`INSERT INTO assignment_calls(assignment, step, step_text, number, purpose)
		SELECT a.id, st.n, st.text, ?, ? FROM assignments a JOIN assignment_steps st ON st.assignment = a.id
		WHERE a.id = ? AND a.state IN (?, ?, ?, ?) AND st.n = ? AND st.text = ? AND st.state = ?
		ON CONFLICT DO NOTHING`, call.Number, call.Purpose, call.Assignment,
		AssignActive, AssignDraft, AssignPaused, AssignWaiting, call.Step, call.StepText, StepTodo)
	return requireAssignmentCallChange(result, err)
}

func (s *Store) PendingAssignmentCalls() ([]AssignmentCall, error) {
	rows, err := s.db.Query(`SELECT c.assignment, c.step, c.step_text, c.number, c.purpose
		FROM assignment_calls c
		JOIN assignments a ON a.id = c.assignment
		JOIN assignment_steps st ON st.assignment = c.assignment AND st.n = c.step AND st.text = c.step_text
		WHERE c.claimed = 0 AND a.state IN (?, ?, ?, ?) AND st.state = ?
		ORDER BY c.assignment DESC, c.step`, AssignActive, AssignDraft, AssignPaused, AssignWaiting, StepTodo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var calls []AssignmentCall
	for rows.Next() {
		var call AssignmentCall
		if err := rows.Scan(&call.Assignment, &call.Step, &call.StepText, &call.Number, &call.Purpose); err != nil {
			return nil, err
		}
		calls = append(calls, call)
	}
	return calls, rows.Err()
}

func (s *Store) CancelAssignmentCall(id int64, step int) error {
	result, err := s.db.Exec(`DELETE FROM assignment_calls WHERE assignment = ? AND step = ? AND claimed = 0`, id, step)
	return requireAssignmentCallChange(result, err)
}

// ClaimAssignmentCall reserves the exact active step before a call can be placed.
// A claimed step remains spent across retries and restarts.
func (s *Store) ClaimAssignmentCall(id int64, step AssignStep) (call *AssignmentCall, alreadyClaimed bool, err error) {
	call = &AssignmentCall{Assignment: id, Step: step.N, StepText: step.Text}
	err = s.db.QueryRow(`UPDATE assignment_calls AS c SET claimed = 1
		WHERE c.assignment = ? AND c.step = ? AND c.step_text = ? AND c.claimed = 0
		  AND EXISTS (SELECT 1 FROM assignments a JOIN assignment_steps st ON st.assignment = a.id
			WHERE a.id = c.assignment AND a.state = ? AND st.n = c.step AND st.text = c.step_text
			  AND st.state = ? AND NOT EXISTS (SELECT 1 FROM assignment_steps prev
				WHERE prev.assignment = a.id AND prev.n < st.n AND prev.state = ?))
		RETURNING number, purpose`, id, step.N, step.Text, AssignActive, StepTodo, StepTodo).Scan(&call.Number, &call.Purpose)
	if err == nil {
		return call, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	err = s.db.QueryRow(`SELECT claimed FROM assignment_calls WHERE assignment = ? AND step = ? AND step_text = ?`,
		id, step.N, step.Text).Scan(&alreadyClaimed)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return nil, alreadyClaimed, err
}

func requireAssignmentCallChange(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errAssignmentCallChanged
	}
	return nil
}
