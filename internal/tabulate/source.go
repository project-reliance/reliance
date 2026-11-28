// Package tabulate builds the tables of an agreement source and the table of
// an artifact source by running their generated code, and gives the verdict
// of the exact check. It runs generated code only through a Runner that its
// caller passes. It keeps no store and opens no file or socket: the caller
// stores the documents.
package tabulate

import (
	"fmt"
	"strconv"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/table"
)

const (
	// maxClauses is the most clauses one agreement source may hold.
	maxClauses = 64
	// maxClauseName keeps room for the prefix "c<k>: " that an agreement
	// puts in front of a clause name when it combines several sources, so
	// the combined name is always a name.
	maxClauseName = 56
	// maxText is the most bytes of a text: a string written by a model or a
	// person.
	maxText = 4096

	aboutValue = "value"
	aboutError = "error"
)

// Clause is one clause of an agreement source: its name, whether it is about
// a value or an error, the function that decides it, and its statement.
type Clause struct{ Name, About, Predicate, Statement string }

// AgreementSource is an agreement source document that passed every rule of
// its type.
type AgreementSource struct {
	Request, Notes, Scope, Module string
	Clauses                       []Clause
}

func docError(rule, path, detail string, args ...any) *format.DocError {
	return &format.DocError{Rule: rule, Path: path, Detail: fmt.Sprintf(detail, args...)}
}

// readText gives a field as a text: a string of at most maxText bytes. A
// string of the format is always valid UTF-8.
func readText(f *format.Fields, name string) (string, error) {
	s, err := f.String(name)
	if err != nil {
		return "", err
	}
	if len(s) > maxText {
		return "", docError("S6", f.Path(name), "the text has %d bytes, more than %d", len(s), maxText)
	}
	return s, nil
}

// ParseAgreementSource reads an agreement-source document by every rule of
// its type, from the value that the strict decoder gave. One function cannot
// have the shape of a value clause and of an error clause at once, so a
// source that names one function for both is refused.
func ParseAgreementSource(v format.Value) (*AgreementSource, error) {
	f, err := format.ReadDocument(v, "agreement-source", "request", "scope", "module", "clauses", "notes")
	if err != nil {
		return nil, err
	}
	src := &AgreementSource{}
	if src.Request, err = readText(f, "request"); err != nil {
		return nil, err
	}
	if src.Scope, err = f.Hash("scope"); err != nil {
		return nil, err
	}
	if src.Module, err = f.Hash("module"); err != nil {
		return nil, err
	}
	items, err := f.List("clauses")
	if err != nil {
		return nil, err
	}
	if len(items) > maxClauses {
		return nil, docError("S6", f.Path("clauses"), "the source has %d clauses, more than %d", len(items), maxClauses)
	}
	src.Clauses = make([]Clause, 0, len(items))
	names := make(map[string]bool, len(items))
	shapes := make(map[string]string, len(items)) // function name to the about of its first clause
	for k, item := range items {
		path := f.Path("clauses") + "[" + strconv.Itoa(k) + "]"
		c, err := readClause(item, path)
		if err != nil {
			return nil, err
		}
		if names[c.Name] {
			return nil, docError("S6", path+".name", "two clauses have the same name")
		}
		names[c.Name] = true
		if about, ok := shapes[c.Predicate]; ok && about != c.About {
			return nil, docError("S6", path+".predicate", "the function %s is named by a value clause and by an error clause", c.Predicate)
		}
		shapes[c.Predicate] = c.About
		src.Clauses = append(src.Clauses, c)
	}
	if src.Notes, err = readText(f, "notes"); err != nil {
		return nil, err
	}
	return src, nil
}

// readClause reads one clause of an agreement source.
func readClause(v format.Value, path string) (Clause, error) {
	f, err := format.ReadRecord(v, path, "name", "about", "predicate", "statement")
	if err != nil {
		return Clause{}, err
	}
	var c Clause
	if c.Name, err = f.Name("name"); err != nil {
		return Clause{}, err
	}
	if len(c.Name) > maxClauseName {
		return Clause{}, docError("S6", f.Path("name"), "the name has %d characters, more than %d", len(c.Name), maxClauseName)
	}
	if c.Name == table.BuiltIn {
		return Clause{}, docError("S6", f.Path("name"), "no clause may have the name of the built-in clause")
	}
	if c.About, err = f.String("about"); err != nil {
		return Clause{}, err
	}
	if c.About != aboutValue && c.About != aboutError {
		return Clause{}, docError("S6", f.Path("about"), "the field \"about\" is neither value nor error")
	}
	if c.Predicate, err = f.String("predicate"); err != nil {
		return Clause{}, err
	}
	if !dialect.IsFunctionName(c.Predicate) {
		return Clause{}, docError("S6", f.Path("predicate"), "the predicate is not a function name")
	}
	if c.Statement, err = readText(f, "statement"); err != nil {
		return Clause{}, err
	}
	return c, nil
}
