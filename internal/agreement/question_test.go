package agreement

import (
	"reflect"
	"slices"
	"testing"
)

func TestNoQuestionWhenAllAgree(t *testing.T) {
	sc := smallScope(t)
	rows := []string{"10", "01", "11", "00", "01"}
	cands := []Candidate{
		rowsCandidate(t, sc, rows...),
		rowsCandidate(t, sc, rows...),
		rowsCandidate(t, sc, rows...),
	}
	alive := []int{0, 1, 2}
	if got := Disagreements(cands, sc, alive); got != 0 {
		t.Fatalf("Disagreements = %d, want 0", got)
	}
	if q, ok := NextQuestion(cands, sc, alive, nil); ok {
		t.Fatalf("NextQuestion = %v, want none", q)
	}
}

func TestNoQuestionWithOneCandidate(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "10", "10", "10"),
		rowsCandidate(t, sc, "01", "01", "01", "01", "01"),
	}
	for _, alive := range [][]int{nil, {0}, {1}} {
		if got := Disagreements(cands, sc, alive); got != 0 {
			t.Fatalf("Disagreements over %v = %d, want 0", alive, got)
		}
		if q, ok := NextQuestion(cands, sc, alive, nil); ok {
			t.Fatalf("NextQuestion over %v = %v, want none", alive, q)
		}
	}
}

func TestFirstDifferingCase(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "01"),
		rowsCandidate(t, sc, "10", "10", "01", "01", "01"),
		rowsCandidate(t, sc, "10", "11", "01", "10", "01"),
	}
	alive := []int{0, 1, 2}
	if got := Disagreements(cands, sc, alive); got != 2 {
		t.Fatalf("Disagreements = %d, want 2", got)
	}
	q, ok := NextQuestion(cands, sc, alive, nil)
	if !ok || q.Case != 1 {
		t.Fatalf("NextQuestion = %v, %v, want case 1", q, ok)
	}
	want := []Option{
		{Outcomes: []Outcome{isFalse}, Candidates: []int{0, 1}},
		{Outcomes: []Outcome{isFalse, isTrue}, Candidates: []int{2}},
	}
	if !reflect.DeepEqual(q.Options, want) {
		t.Fatalf("options = %v, want %v", q.Options, want)
	}

	// Only the candidates in alive count.
	alive = []int{0, 1}
	if got := Disagreements(cands, sc, alive); got != 1 {
		t.Fatalf("Disagreements over [0 1] = %d, want 1", got)
	}
	q, ok = NextQuestion(cands, sc, alive, nil)
	if !ok || q.Case != 3 {
		t.Fatalf("NextQuestion over [0 1] = %v, %v, want case 3", q, ok)
	}
}

// A case with a decision is skipped, whatever its kind, even when the
// candidates still differ on it.
func TestCaseWithDecisionIsSkipped(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "11", "10", "10", "10"),
		rowsCandidate(t, sc, "10", "01", "10", "01", "10"),
	}
	alive := []int{0, 1}

	tests := []struct {
		name string
		ds   []Decision
		want int
		ok   bool
	}{
		{"no decision", nil, 1, true},
		{"a later decision", []Decision{later(0, 1)}, 3, true},
		{"an accept", []Decision{accept(0, 1, isTrue)}, 3, true},
		{"a reject", []Decision{reject(0, 1, isError)}, 3, true},
		{"a decision on another case", []Decision{later(0, 4)}, 1, true},
		{"decisions on both", []Decision{later(0, 1), later(1, 3)}, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, ok := NextQuestion(cands, sc, alive, tc.ds)
			if ok != tc.ok || (ok && q.Case != tc.want) {
				t.Fatalf("NextQuestion = %v, %v, want case %d, %v", q, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestOptionsOrderedBySmallestCandidate(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		candidate(t, sc, valueClause("v", "10", "10", "10", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "01", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "10", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "11", "10", "10"), errorClause("e", "00100")),
		candidate(t, sc, valueClause("v", "10", "10", "01", "10", "10")),
	}

	q, ok := NextQuestion(cands, sc, []int{0, 1, 2, 3, 4}, nil)
	if !ok || q.Case != 2 {
		t.Fatalf("NextQuestion = %v, %v, want case 2", q, ok)
	}
	want := []Option{
		{Outcomes: []Outcome{isFalse}, Candidates: []int{0, 2}},
		{Outcomes: []Outcome{isTrue}, Candidates: []int{1, 4}},
		{Outcomes: []Outcome{isFalse, isTrue, isError}, Candidates: []int{3}},
	}
	if !reflect.DeepEqual(q.Options, want) {
		t.Fatalf("options = %v, want %v", q.Options, want)
	}

	// Without candidate 0, the option of candidate 1 comes first.
	q, ok = NextQuestion(cands, sc, []int{1, 2, 3, 4}, nil)
	if !ok || q.Case != 2 {
		t.Fatalf("NextQuestion = %v, %v, want case 2", q, ok)
	}
	want = []Option{
		{Outcomes: []Outcome{isTrue}, Candidates: []int{1, 4}},
		{Outcomes: []Outcome{isFalse}, Candidates: []int{2}},
		{Outcomes: []Outcome{isFalse, isTrue, isError}, Candidates: []int{3}},
	}
	if !reflect.DeepEqual(q.Options, want) {
		t.Fatalf("options = %v, want %v", q.Options, want)
	}
}

// The indexes in alive are read as a set: their order and repeats do not
// matter, and an index that names no candidate is left out.
func TestAliveIsReadAsASet(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "10", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "01", "10", "01"),
	}
	alive := []int{2, 0, 0, 7, -1}
	if got := Disagreements(cands, sc, alive); got != 2 {
		t.Fatalf("Disagreements = %d, want 2", got)
	}
	q, ok := NextQuestion(cands, sc, alive, nil)
	want := Question{Case: 2, Options: []Option{
		{Outcomes: []Outcome{isFalse}, Candidates: []int{0}},
		{Outcomes: []Outcome{isTrue}, Candidates: []int{2}},
	}}
	if !ok || !reflect.DeepEqual(q, want) {
		t.Fatalf("NextQuestion = %v, %v, want %v", q, ok, want)
	}
}

// QuestionAt groups the candidates for any case, also one on which they
// all agree or on which a decision stands, by the rules of NextQuestion.
func TestQuestionAt(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		candidate(t, sc, valueClause("v", "10", "10", "10", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "01", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "10", "10", "10")),
		candidate(t, sc, valueClause("v", "10", "10", "11", "10", "10"), errorClause("e", "00100")),
		candidate(t, sc, valueClause("v", "10", "10", "01", "10", "10")),
	}
	tests := []struct {
		name  string
		alive []int
		i     int
		want  []Option
	}{
		{"the case NextQuestion asks", []int{0, 1, 2, 3, 4}, 2, []Option{
			{Outcomes: []Outcome{isFalse}, Candidates: []int{0, 2}},
			{Outcomes: []Outcome{isTrue}, Candidates: []int{1, 4}},
			{Outcomes: []Outcome{isFalse, isTrue, isError}, Candidates: []int{3}},
		}},
		{"a case on which all agree", []int{0, 1, 2, 3, 4}, 0, []Option{
			{Outcomes: []Outcome{isFalse}, Candidates: []int{0, 1, 2, 3, 4}},
		}},
		{"only the alive count, as a set", []int{4, 1, 1, 9, -2}, 2, []Option{
			{Outcomes: []Outcome{isTrue}, Candidates: []int{1, 4}},
		}},
		{"one candidate", []int{3}, 2, []Option{
			{Outcomes: []Outcome{isFalse, isTrue, isError}, Candidates: []int{3}},
		}},
		{"no candidate", nil, 2, nil},
		{"a case outside the scope", []int{0, 1}, 5, nil},
		{"a negative case", []int{0, 1}, -1, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := QuestionAt(cands, sc, tc.alive, tc.i)
			want := Question{Case: tc.i, Options: tc.want}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("QuestionAt = %v, want %v", got, want)
			}
		})
	}

	// On the case that NextQuestion asks, both give the same question.
	next, ok := NextQuestion(cands, sc, []int{0, 1, 2, 3, 4}, nil)
	if !ok {
		t.Fatal("NextQuestion gives no question")
	}
	if at := QuestionAt(cands, sc, []int{0, 1, 2, 3, 4}, next.Case); !reflect.DeepEqual(at, next) {
		t.Fatalf("QuestionAt = %v, NextQuestion = %v", at, next)
	}
}

// question3 is a question whose options show false, true and the error.
var question3 = Question{
	Case: 2,
	Options: []Option{
		{Outcomes: []Outcome{isTrue}, Candidates: []int{0}},
		{Outcomes: []Outcome{isFalse, isTrue}, Candidates: []int{1, 3}},
		{Outcomes: []Outcome{isError}, Candidates: []int{2}},
	},
}

func TestAnswer(t *testing.T) {
	tests := []struct {
		name    string
		q       Question
		chosen  []Outcome
		nextSeq int
		want    []Decision
	}{
		{
			name:   "one outcome",
			q:      question3,
			chosen: []Outcome{isFalse},
			want:   []Decision{accept(0, 2, isFalse), reject(1, 2, isTrue), reject(2, 2, isError)},
		},
		{
			name:    "an answer that keeps two outcomes",
			q:       question3,
			chosen:  []Outcome{isError, isTrue},
			nextSeq: 7,
			want:    []Decision{accept(7, 2, isError), accept(8, 2, isTrue), reject(9, 2, isFalse)},
		},
		{
			name: "none of these, this one",
			q: Question{Case: 4, Options: []Option{
				{Outcomes: []Outcome{isTrue}, Candidates: []int{0}},
				{Outcomes: []Outcome{isFalse}, Candidates: []int{1}},
			}},
			chosen:  []Outcome{isError},
			nextSeq: 3,
			want:    []Decision{accept(3, 4, isError), reject(4, 4, isTrue), reject(5, 4, isFalse)},
		},
		{
			name:   "every outcome shown is chosen",
			q:      question3,
			chosen: []Outcome{isTrue, isFalse, isError},
			want:   []Decision{accept(0, 2, isTrue), accept(1, 2, isFalse), accept(2, 2, isError)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Answer(tc.q, tc.chosen, tc.nextSeq)
			if err != nil {
				t.Fatalf("Answer: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Answer = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnswerRefusesABadChoice(t *testing.T) {
	tests := []struct {
		name   string
		chosen []Outcome
	}{
		{"an empty choice", nil},
		{"an empty list", []Outcome{}},
		{"an outcome chosen twice", []Outcome{isTrue, isFalse, isTrue}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Answer(question3, tc.chosen, 0)
			if err == nil {
				t.Fatalf("Answer = %v, want an error", got)
			}
			if got != nil {
				t.Fatalf("Answer gave decisions %v with an error", got)
			}
		})
	}
}

func TestDefer(t *testing.T) {
	got := Defer(question3, 5)
	if want := later(5, 2); got != want {
		t.Fatalf("Defer = %v, want %v", got, want)
	}
}

// The decisions of an answer and of a deferral make a log that InForce
// accepts, and the answer keeps the candidates of the chosen option.
func TestAnswerMakesAGoodLog(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "01"),
		rowsCandidate(t, sc, "10", "10", "10", "10", "01"),
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
	}
	alive := Alive(cands, sc, nil)
	q, ok := NextQuestion(cands, sc, alive, nil)
	if !ok || q.Case != 2 {
		t.Fatalf("NextQuestion = %v, %v, want case 2", q, ok)
	}
	log, err := Answer(q, []Outcome{isTrue}, 0)
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	ds, err := InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	alive = Alive(cands, sc, ds)
	if !slices.Equal(alive, []int{0, 2}) {
		t.Fatalf("Alive = %v, want [0 2]", alive)
	}

	q, ok = NextQuestion(cands, sc, alive, ds)
	if !ok || q.Case != 4 {
		t.Fatalf("NextQuestion = %v, %v, want case 4", q, ok)
	}
	log = append(log, Defer(q, len(log)))
	ds, err = InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if !slices.Equal(Alive(cands, sc, ds), []int{0, 2}) {
		t.Fatalf("a deferral dropped a candidate")
	}
	if q, ok := NextQuestion(cands, sc, alive, ds); ok {
		t.Fatalf("NextQuestion after the deferral = %v, want none", q)
	}
}
