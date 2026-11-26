package table

import (
	"reliance/internal/format"
	"reliance/internal/scope"
)

// FunctionArtifact is an artifact table of a function that passed section
// 7.4.
type FunctionArtifact struct {
	hash     string
	outcomes []format.Outcome
}

// ParseFunctionArtifact reads an artifact table over the scope sc. Every
// outcome value must fit in the value size limit of sz; it may be any
// value, also one outside the outcome scope. The error is a
// *format.DocError, or the error of sz.Check.
func ParseFunctionArtifact(v format.Value, sc *scope.Function, sz scope.Sizes) (*FunctionArtifact, error) {
	if err := sz.Check(); err != nil {
		return nil, err
	}
	f, err := format.ReadDocument(v, "function-artifact-table", "scope", "outcomes")
	if err != nil {
		return nil, err
	}
	h, err := f.Hash("scope")
	if err != nil {
		return nil, err
	}
	if h != sc.Hash() {
		return nil, docError("S6", f.Path("scope"), "the artifact table is for another scope")
	}
	items, err := f.List("outcomes")
	if err != nil {
		return nil, err
	}
	if len(items) != sc.Cases() {
		return nil, docError("S6", f.Path("outcomes"), "the table has %d outcomes, not one for each of the %d cases", len(items), sc.Cases())
	}
	a := &FunctionArtifact{hash: format.Hash(v), outcomes: make([]format.Outcome, len(items))}
	for i, item := range items {
		if a.outcomes[i], err = format.ParseOutcome(item, itemPath(f.Path("outcomes"), i), sz.MaxValueBytes); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// Hash gives the hash of the canonical text of the artifact table.
func (a *FunctionArtifact) Hash() string { return a.hash }

// Outcome gives the outcome of case i.
func (a *FunctionArtifact) Outcome(i int) format.Outcome {
	if i < 0 || i >= len(a.outcomes) {
		return format.Outcome{Kind: format.OutcomeFault}
	}
	return a.outcomes[i]
}
