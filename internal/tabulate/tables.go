package tabulate

import (
	"context"
	"errors"
	"fmt"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// BuildTables builds an agreement source into tables. It loads module once
// in one runner of the role predicates, and calls the predicates for every
// case in case order, every clause in its order, and for a value clause
// every value of the outcome scope in index order. module must be the bytes
// whose hash is src.Module, and sc must be the scope src.Scope names;
// otherwise it returns an error before any runner starts.
//
// A build that succeeds gives the tables document and its build record. A
// build that stops gives a Problem and two null values.
func BuildTables(ctx context.Context, start Start, p *profile.Profile, gate Identity,
	sc *scope.Function, src *AgreementSource, srcHash string, module []byte) (tables, record format.Value, prob *Problem, err error) {
	if err := checkCommon(start, p, gate); err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	switch {
	case sc == nil:
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: no scope")
	case src == nil:
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: no agreement source")
	case !format.IsHash(srcHash):
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: the hash of the agreement source is not a hash")
	case format.HashBytes(module) != src.Module:
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: the module is not the one that the agreement source names")
	case sc.Hash() != src.Scope:
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: the scope is not the one that the agreement source names")
	}
	needs, err := predicateNeeds(src.Clauses)
	if err != nil {
		return format.Value{}, format.Value{}, nil, err
	}

	b := newTableBits(sc, src.Clauses)
	if prob := runOne(ctx, start, p, RolePredicates, p.BuildTime(), module, needs, b.fill); prob != nil {
		return format.Value{}, format.Value{}, prob, nil
	}
	tables = b.document(sc.Hash())
	// The tables are read back as any reader would read them, so a fault
	// of this package can never give a document that does not parse.
	if _, err := table.ParseFunctionTables(tables, sc); err != nil {
		return format.Value{}, format.Value{}, nil, fmt.Errorf("tabulate: the built tables are not well formed: %w", err)
	}
	record, err = buildRecord("tables", format.Hash(tables), srcHash, src.Module, p, gate)
	if err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	return tables, record, nil, nil
}

// predicateNeeds gives one need for each distinct predicate, in the order in
// which the clauses first name them: 2 parameters for a value clause and 1
// for an error clause. It also refuses clauses that a source made by hand
// could hold and ParseAgreementSource would refuse.
func predicateNeeds(clauses []Clause) ([]dialect.Need, error) {
	var needs []dialect.Need
	params := make(map[string]int, len(clauses))
	names := make(map[string]bool, len(clauses))
	if len(clauses) > maxClauses {
		return nil, fmt.Errorf("tabulate: the source has %d clauses, more than %d", len(clauses), maxClauses)
	}
	for _, c := range clauses {
		if !format.IsName(c.Name) || len(c.Name) > maxClauseName || c.Name == table.BuiltIn || names[c.Name] {
			return nil, fmt.Errorf("tabulate: the clause name %q cannot be used", c.Name)
		}
		names[c.Name] = true
		n := 2
		switch c.About {
		case aboutValue:
		case aboutError:
			n = 1
		default:
			return nil, fmt.Errorf("tabulate: the clause %q is about neither a value nor an error", c.Name)
		}
		if !dialect.IsFunctionName(c.Predicate) {
			return nil, fmt.Errorf("tabulate: the predicate of the clause %q is not a function name", c.Name)
		}
		if have, ok := params[c.Predicate]; ok {
			if have != n {
				return nil, fmt.Errorf("tabulate: the function %s is named by a value clause and by an error clause", c.Predicate)
			}
			continue
		}
		params[c.Predicate] = n
		needs = append(needs, dialect.Need{Name: c.Predicate, Params: n})
	}
	return needs, nil
}

// tableBits holds the bits of every clause while a build runs, as the
// characters 0 and 1. A value clause has N * M of them, row after row, and
// an error clause has N.
type tableBits struct {
	sc       *scope.Function
	clauses  []Clause
	outcomes []format.Value // the values of the outcome scope in index order
	bits     [][]byte
}

func newTableBits(sc *scope.Function, clauses []Clause) *tableBits {
	n, m := sc.Cases(), sc.Outcomes()
	b := &tableBits{sc: sc, clauses: clauses, outcomes: make([]format.Value, m), bits: make([][]byte, len(clauses))}
	for j := range b.outcomes {
		b.outcomes[j] = sc.OutcomeScope().At(uint64(j))
	}
	for k, c := range clauses {
		size := n
		if c.About == aboutValue {
			size = n * m
		}
		b.bits[k] = make([]byte, size)
	}
	return b
}

// fill makes every call of the build in order, and stops at the first call
// that has no result or does not decide.
func (b *tableBits) fill(s *session) *Problem {
	m := len(b.outcomes)
	for i := range b.sc.Cases() {
		x := b.sc.Input(i)
		for k, c := range b.clauses {
			if c.About == aboutError {
				bit, prob := decide(s, c.Predicate, At{Clause: c.Name, Case: i}, x)
				if prob != nil {
					return prob
				}
				b.bits[k][i] = bit
				continue
			}
			for j, y := range b.outcomes {
				at := At{Clause: c.Name, Case: i, Outcome: &format.Outcome{Kind: format.OutcomeValue, Value: y}}
				bit, prob := decide(s, c.Predicate, at, x, y)
				if prob != nil {
					return prob
				}
				b.bits[k][i*m+j] = bit
			}
		}
	}
	return nil
}

// decide runs one predicate call and gives its bit: '1' for true and '0'
// for false. Any other outcome is the problem "predicate cannot decide" at
// this call.
func decide(s *session, name string, at At, args ...format.Value) (byte, *Problem) {
	o, ok := s.call(name, args...)
	if !ok {
		return 0, noResult()
	}
	if o.Kind == format.OutcomeValue {
		if v, isBool := o.Value.AsBool(); isBool {
			if v {
				return '1', nil
			}
			return '0', nil
		}
	}
	return 0, &Problem{Reason: reasonCannotDecide, At: &at}
}

// document gives the tables document, with the clauses in the order of the
// source.
func (b *tableBits) document(scopeHash string) format.Value {
	m := len(b.outcomes)
	clauses := make([]format.Value, len(b.clauses))
	for k, c := range b.clauses {
		name := format.MustString(c.Name)
		if c.About == aboutError {
			clauses[k] = format.MustRecord(
				format.Field{Key: "name", Value: name},
				format.Field{Key: "about", Value: format.MustString(aboutError)},
				format.Field{Key: "cases", Value: format.MustString(string(b.bits[k]))},
			)
			continue
		}
		rows := make([]format.Value, b.sc.Cases())
		for i := range rows {
			rows[i] = format.MustString(string(b.bits[k][i*m : (i+1)*m]))
		}
		clauses[k] = format.MustRecord(
			format.Field{Key: "name", Value: name},
			format.Field{Key: "about", Value: format.MustString(aboutValue)},
			format.Field{Key: "rows", Value: format.List(rows)},
		)
	}
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("function-tables")},
		format.Field{Key: "scope", Value: format.MustString(scopeHash)},
		format.Field{Key: "clauses", Value: format.List(clauses)},
	)
}
