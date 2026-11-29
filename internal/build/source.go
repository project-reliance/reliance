// Package build builds a scope document from its scope source and, when the
// source names a filter, from a module that decides the filter
// (docs/interface.md sections 8 and 9.3, steps 5 to 9). It runs generated
// code only through the workers that its caller lets it start. It keeps no
// store and reads no command line: the caller stores the documents.
package build

import (
	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/scope"
)

const (
	sourceType   = "scope-source"
	kindFunction = "function"
)

// Source is a scope source document that passed every rule of its type.
type Source struct {
	value    format.Value
	inputs   *scope.Desc
	outcomes *scope.Desc
	filter   string // the name of the filter function, or "" when where is null
}

// ParseSource reads a scope source document by the rules of its type, from
// the value that the strict decoder gave. Stage 2 knows the kind function
// only. The error is a *format.DocError.
func ParseSource(v format.Value) (*Source, error) {
	f, err := format.ReadDocument(v, sourceType, "kind", "inputs", "where", "outcomes")
	if err != nil {
		return nil, err
	}
	kind, err := f.String("kind")
	if err != nil {
		return nil, err
	}
	if kind != kindFunction {
		return nil, &format.DocError{Rule: "S6", Path: f.Path("kind"), Detail: "the kind is not function"}
	}
	src := &Source{value: v}
	if src.inputs, err = scope.Parse(f.Value("inputs"), f.Path("inputs")); err != nil {
		return nil, err
	}
	if where := f.Value("where"); where.Kind() != format.KindNull {
		name, ok := where.AsString()
		if !ok || !dialect.IsFunctionName(name) {
			return nil, &format.DocError{Rule: "S6", Path: f.Path("where"), Detail: "the field \"where\" is neither null nor a function name"}
		}
		src.filter = name
	}
	if src.outcomes, err = scope.Parse(f.Value("outcomes"), f.Path("outcomes")); err != nil {
		return nil, err
	}
	return src, nil
}

// Value gives the document as it was parsed.
func (s *Source) Value() format.Value { return s.value }

// Filter gives the name of the filter function, or "" when where is null.
func (s *Source) Filter() string { return s.filter }
