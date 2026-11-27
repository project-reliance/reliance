// Package table reads the documents of a function agreement (sections 7.2
// to 7.4 of the data format) and runs the exact function check (section 8).
package table

import (
	"fmt"
	"strconv"

	"reliance/internal/format"
	"reliance/internal/scope"
)

// BuiltIn is the name of the clause that every agreement has and no table
// stores.
const BuiltIn = "gives an outcome"

// clause is one clause of the tables. A value clause keeps its rows as one
// packed array of N * M bits, row after row. An error clause keeps N bits.
type clause struct {
	name    string
	isError bool
	bits    []uint64
}

func (c *clause) allowsValue(m, i, j int) bool { return getBit(c.bits, i*m+j) }

func (c *clause) allowsError(i int) bool { return getBit(c.bits, i) }

// FunctionTables are tables of a function agreement that passed section 7.2.
type FunctionTables struct {
	hash    string
	n, m    int
	clauses []clause

	// values holds the bits of every value clause joined by AND, or nil
	// when there is no value clause and so every value is allowed. errors
	// holds the bits of every error clause joined by AND, or nil when there
	// is no error clause and so no error is allowed.
	values []uint64
	errors []uint64
}

func docError(rule, path, detail string, args ...any) *format.DocError {
	return &format.DocError{Rule: rule, Path: path, Detail: fmt.Sprintf(detail, args...)}
}

func itemPath(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}

// ParseFunctionTables reads tables of a function agreement over the scope
// sc. The error is a *format.DocError.
func ParseFunctionTables(v format.Value, sc *scope.Function) (*FunctionTables, error) {
	f, err := format.ReadDocument(v, "function-tables", "scope", "clauses")
	if err != nil {
		return nil, err
	}
	h, err := f.Hash("scope")
	if err != nil {
		return nil, err
	}
	if h != sc.Hash() {
		return nil, docError("S6", f.Path("scope"), "the tables are for another scope")
	}
	items, err := f.List("clauses")
	if err != nil {
		return nil, err
	}
	t := &FunctionTables{hash: format.Hash(v), n: sc.Cases(), m: sc.Outcomes()}
	seen := make(map[string]bool, len(items))
	for k, item := range items {
		c, err := t.readClause(item, itemPath(f.Path("clauses"), k))
		if err != nil {
			return nil, err
		}
		if c.name == BuiltIn {
			return nil, docError("S6", itemPath(f.Path("clauses"), k)+".name", "no clause may have the name of the built-in clause")
		}
		if seen[c.name] {
			return nil, docError("S6", itemPath(f.Path("clauses"), k)+".name", "two clauses have the same name")
		}
		seen[c.name] = true
		t.clauses = append(t.clauses, c)
	}
	t.join()
	return t, nil
}

// readClause reads one clause of either shape.
func (t *FunctionTables) readClause(v format.Value, path string) (clause, error) {
	if v.Kind() != format.KindRecord {
		return clause{}, docError("S1", path, "a clause is a record")
	}
	aboutValue, ok := v.Get("about")
	if !ok {
		return clause{}, docError("S5", path+".about", "the field \"about\" is missing")
	}
	about, ok := aboutValue.AsString()
	if !ok || (about != "value" && about != "error") {
		return clause{}, docError("S6", path+".about", "the field \"about\" is neither value nor error")
	}
	if about == "error" {
		f, err := format.ReadRecord(v, path, "name", "about", "cases")
		if err != nil {
			return clause{}, err
		}
		name, err := f.Name("name")
		if err != nil {
			return clause{}, err
		}
		b, err := f.Bits("cases", t.n)
		if err != nil {
			return clause{}, err
		}
		c := clause{name: name, isError: true, bits: make([]uint64, wordsFor(t.n))}
		for i := range t.n {
			if b.Get(i) {
				setBit(c.bits, i)
			}
		}
		return c, nil
	}
	f, err := format.ReadRecord(v, path, "name", "about", "rows")
	if err != nil {
		return clause{}, err
	}
	name, err := f.Name("name")
	if err != nil {
		return clause{}, err
	}
	rows, err := f.List("rows")
	if err != nil {
		return clause{}, err
	}
	if len(rows) != t.n {
		return clause{}, docError("S6", f.Path("rows"), "the clause has %d rows, not one for each of the %d cases", len(rows), t.n)
	}
	// First test the length of every row. Only then is the document known
	// to hold N * M bytes of rows, so the bits that follow are sized by
	// what was read and never by a number alone.
	for i, row := range rows {
		s, ok := row.AsString()
		at := itemPath(f.Path("rows"), i)
		if !ok {
			return clause{}, docError("S6", at, "a row is a string of bits")
		}
		if len(s) != t.m {
			return clause{}, docError("S6", at, "the row has %d bits, not one for each of the %d outcomes", len(s), t.m)
		}
	}
	c := clause{name: name, bits: make([]uint64, wordsFor(t.n*t.m))}
	for i, row := range rows {
		s, _ := row.AsString()
		at := itemPath(f.Path("rows"), i)
		base := i * t.m
		for j := 0; j < len(s); j++ {
			switch s[j] {
			case '0':
			case '1':
				setBit(c.bits, base+j)
			default:
				return clause{}, docError("S6", at, "character %d of the row is not 0 or 1", j)
			}
		}
	}
	return c, nil
}

// join builds the allowed values and the allowed errors once, so that the
// questions about allowed outcomes need no loop over the clauses.
func (t *FunctionTables) join() {
	for _, c := range t.clauses {
		target := &t.values
		if c.isError {
			target = &t.errors
		}
		if *target == nil {
			*target = append([]uint64(nil), c.bits...)
			continue
		}
		for w := range *target {
			(*target)[w] &= c.bits[w]
		}
	}
}

// Hash gives the hash of the canonical text of the tables.
func (t *FunctionTables) Hash() string { return t.hash }

// ClauseNames gives the names of the clauses that the tables store, in
// their order. The built-in clause is not among them.
func (t *FunctionTables) ClauseNames() []string {
	names := make([]string, len(t.clauses))
	for k, c := range t.clauses {
		names[k] = c.name
	}
	return names
}

// HasErrorClause tells whether the tables hold an error clause.
func (t *FunctionTables) HasErrorClause() bool { return t.errors != nil }

// AllowsValue tells whether every value clause has a 1 for case i and the
// outcome with index j.
func (t *FunctionTables) AllowsValue(i, j int) bool {
	if i < 0 || i >= t.n || j < 0 || j >= t.m {
		return false
	}
	return t.values == nil || getBit(t.values, i*t.m+j)
}

// AllowsError tells whether an error is allowed for case i: the tables hold
// an error clause, and every error clause has a 1 for case i.
func (t *FunctionTables) AllowsError(i int) bool {
	if i < 0 || i >= t.n {
		return false
	}
	return t.errors != nil && getBit(t.errors, i)
}

func wordsFor(bits int) int { return (bits + 63) / 64 }

func setBit(words []uint64, k int) { words[k/64] |= 1 << (k % 64) }

func getBit(words []uint64, k int) bool { return words[k/64]&(1<<(k%64)) != 0 }
