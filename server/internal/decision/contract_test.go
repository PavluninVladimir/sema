package decision

import "testing"

func TestDecisionValidatesOperations(t *testing.T) {
	n, yes, confidence := 2, true, 0.8
	options := map[string]string{"x": "Первый", "y": "Второй"}
	r := Request{Scenario: "eval", CriteriaVersion: "1", Questions: []Question{
		{ID: "kind", Kind: Classify, Criteria: options},
		{ID: "choice", Kind: Choose, Criteria: options},
		{ID: "score", Kind: Score, Min: 1, Max: 3},
		{ID: "rank", Kind: Rank, Criteria: options},
		{ID: "verify", Kind: Verify},
	}}
	answer := Result{Model: "fixture", Answers: map[string]Answer{
		"kind":   {Choice: "x", Confidence: &confidence, Probabilities: map[string]float64{"x": 0.8, "y": 0.2}},
		"choice": {Insufficient: true},
		"score":  {Score: &n},
		"rank":   {Rank: []string{"y", "x"}},
		"verify": {Verified: &yes},
	}}
	if err := r.Validate(answer); err != nil {
		t.Fatal(err)
	}
	answer.Answers["rank"] = Answer{Rank: []string{"x", "x"}}
	if err := r.Validate(answer); err == nil {
		t.Fatal("повторы кандидатов прошли проверку")
	}
}
