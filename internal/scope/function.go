package scope

import (
	"fmt"
	"math"
	"math/bits"

	"reliance/internal/format"
)

// The kinds of scope document.
const (
	kindFunction = "function"
	kindHandler  = "handler"
)

// DocumentKind reads only `kind` of a scope document, after rules S1 to S3.
// The other fields are not looked at. The error is a *format.DocError.
func DocumentKind(v format.Value) (string, error) {
	// Name every field the record holds, so that only S1 to S3 can fail.
	var names []string
	if fields, ok := v.AsRecord(); ok {
		for _, f := range fields {
			if f.Key != "format" && f.Key != "type" {
				names = append(names, f.Key)
			}
		}
	}
	if _, err := format.ReadDocument(v, "scope", names...); err != nil {
		return "", err
	}
	kindValue, ok := v.Get("kind")
	if !ok {
		return "", docError("S5", "kind", "the field \"kind\" is missing")
	}
	kind, ok := kindValue.AsString()
	if !ok {
		return "", docError("S6", "kind", "the field \"kind\" is not a string")
	}
	if kind != kindFunction && kind != kindHandler {
		return "", docError("S6", "kind", "the kind is neither function nor handler")
	}
	return kind, nil
}

// Function is a scope document of kind function that passed section 7.1.
type Function struct {
	hash     string
	inputs   *Desc
	outcomes *Desc
	cases    int // N
	count    int // M

	// With a filter: the filter bits packed in words, the number of 1 bits
	// before each word, and the base index of each case. All three are nil
	// when the filter is null.
	filter []uint64
	before []int
	kept   []uint64
}

func tooLarge(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrTooLarge}, args...)...)
}

// ParseFunction reads a scope document of kind function (section 7.1). The
// error is a *format.DocError, or an error that wraps ErrTooLarge.
func ParseFunction(v format.Value, sz Sizes) (*Function, error) {
	if err := sz.Check(); err != nil {
		return nil, err
	}
	kind, err := DocumentKind(v)
	if err != nil {
		return nil, err
	}
	if kind != kindFunction {
		return nil, docError("S6", "kind", "the scope is not of kind function")
	}
	f, err := format.ReadDocument(v, "scope", "kind", "inputs", "filter", "outcomes")
	if err != nil {
		return nil, err
	}
	sc := &Function{hash: format.Hash(v)}
	if sc.inputs, err = Parse(f.Value("inputs"), f.Path("inputs")); err != nil {
		return nil, err
	}
	if sc.outcomes, err = Parse(f.Value("outcomes"), f.Path("outcomes")); err != nil {
		return nil, err
	}
	filterText, hasFilter, err := readFilter(f)
	if err != nil {
		return nil, err
	}

	// Size rule 1: the count of inputs.
	base, over := sc.inputs.Count(uint64(sz.MaxCases))
	if over {
		return nil, tooLarge("the inputs have more values than the case limit of %d", sz.MaxCases)
	}

	sc.cases = int(base)
	if hasFilter {
		if uint64(len(filterText)) != base {
			return nil, docError("S6", f.Path("filter"), "the filter has %d bits, not one for each of the %d base inputs", len(filterText), base)
		}
		sc.setFilter(filterText)
		if sc.cases == 0 || sc.cases == len(filterText) {
			return nil, docError("S6", f.Path("filter"), "a filter must hold at least one 1 and at least one 0")
		}
	}

	// Size rule 2: the largest sizes, tested on the descriptions.
	if _, over := sc.inputs.LargestSize(uint64(sz.MaxValueBytes)); over {
		return nil, tooLarge("an input can be larger than the value size limit of %d bytes", sz.MaxValueBytes)
	}
	if _, over := sc.outcomes.LargestSize(uint64(sz.MaxValueBytes)); over {
		return nil, tooLarge("an outcome can be larger than the value size limit of %d bytes", sz.MaxValueBytes)
	}

	// Size rule 3: N * M, with a product that cannot wrap.
	m, over := sc.outcomes.Count(math.MaxUint64)
	hi, lo := bits.Mul64(uint64(sc.cases), m)
	if over || hi != 0 || lo > uint64(sz.MaxPairs) {
		return nil, tooLarge("the scope has more pairs of case and outcome than the pair limit of %d", sz.MaxPairs)
	}
	sc.count = int(m)
	return sc, nil
}

// readFilter gives the text of the filter and true, or false for null. It
// tests only that the filter is null or a string of 0 and 1.
func readFilter(f *format.Fields) (string, bool, error) {
	v := f.Value("filter")
	if v.Kind() == format.KindNull {
		return "", false, nil
	}
	s, ok := v.AsString()
	if !ok {
		return "", false, docError("S6", f.Path("filter"), "the filter is neither null nor bits")
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' && s[i] != '1' {
			return "", false, docError("S6", f.Path("filter"), "character %d of the filter is not 0 or 1", i)
		}
	}
	return s, true, nil
}

// setFilter packs the filter and builds the running counts once, so that
// CaseOf and Input take constant time. It sets the number of cases.
func (sc *Function) setFilter(s string) {
	words := make([]uint64, (len(s)+63)/64)
	for i := 0; i < len(s); i++ {
		if s[i] == '1' {
			words[i/64] |= 1 << (i % 64)
		}
	}
	before := make([]int, len(words))
	ones := 0
	for w, word := range words {
		before[w] = ones
		ones += bits.OnesCount64(word)
	}
	kept := make([]uint64, 0, ones)
	for i := 0; i < len(s); i++ {
		if s[i] == '1' {
			kept = append(kept, uint64(i))
		}
	}
	sc.filter, sc.before, sc.kept, sc.cases = words, before, kept, ones
}

// Hash gives the hash of the canonical text of the document.
func (sc *Function) Hash() string { return sc.hash }

// Cases gives N, the number of cases.
func (sc *Function) Cases() int { return sc.cases }

// Outcomes gives M, the count of the outcome scope.
func (sc *Function) Outcomes() int { return sc.count }

// OutcomeScope gives the description of the outcome scope.
func (sc *Function) OutcomeScope() *Desc { return sc.outcomes }

// CaseOf gives the case number of an input, and false when the input is not
// a base input or is not kept by the filter.
func (sc *Function) CaseOf(input format.Value) (int, bool) {
	i, ok := sc.inputs.Index(input)
	if !ok {
		return 0, false
	}
	if sc.filter == nil {
		return int(i), true
	}
	w, bit := i/64, i%64
	word := sc.filter[w]
	if word&(1<<bit) == 0 {
		return 0, false
	}
	return sc.before[w] + bits.OnesCount64(word&(1<<bit-1)), true
}

// Input gives the input of case i. Call it only with i from 0 to N - 1.
// For any other i it gives null.
func (sc *Function) Input(i int) format.Value {
	if i < 0 || i >= sc.cases {
		return format.Null()
	}
	if sc.filter == nil {
		return sc.inputs.At(uint64(i))
	}
	return sc.inputs.At(sc.kept[i])
}
