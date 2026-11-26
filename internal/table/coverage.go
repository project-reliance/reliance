package table

import "reliance/internal/format"

// Coverage is a coverage document that passed section 7.3. A 1 marks an
// open case.
type Coverage struct {
	hash    string
	open    format.Bits
	covered int
}

// ParseCoverage reads a coverage of the tables with the hash tablesHash,
// over the given number of cases. The error is a *format.DocError.
func ParseCoverage(v format.Value, tablesHash string, cases int) (*Coverage, error) {
	f, err := format.ReadDocument(v, "coverage", "tables", "open")
	if err != nil {
		return nil, err
	}
	h, err := f.Hash("tables")
	if err != nil {
		return nil, err
	}
	if h != tablesHash {
		return nil, docError("S6", f.Path("tables"), "the coverage is for other tables")
	}
	open, err := f.Bits("open", cases)
	if err != nil {
		return nil, err
	}
	return &Coverage{hash: format.Hash(v), open: open, covered: cases - open.Ones()}, nil
}

// Hash gives the hash of the canonical text of the coverage.
func (c *Coverage) Hash() string { return c.hash }

// Open tells whether case i is open.
func (c *Coverage) Open(i int) bool { return c.open.Get(i) }

// Covered gives the number of covered cases.
func (c *Coverage) Covered() int { return c.covered }
