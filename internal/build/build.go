package build

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"unicode/utf8"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

// Worker is one restricted process that loads one source once and then
// answers calls of it. *worker.Worker has these methods. An error of Load
// is a *dialect.LoadError when the source does not load. Any other error of
// Load or Call means that the work had no result. Such an error wraps the
// error of the context when the context ended first.
type Worker interface {
	Load(ctx context.Context, source []byte, needs []dialect.Need) error
	Call(ctx context.Context, name string, args ...format.Value) (kind format.OutcomeKind, value []byte, err error)
	Stop()
}

// Start starts one worker for the module of a scope and waits until it is
// ready. An error means that the worker could not be started. It wraps the
// error of the context when the context ended first.
type Start func(ctx context.Context) (Worker, error)

// Gate is what a build record says about the gate: its version and its
// revision, as the command version gives them (interface section 8).
type Gate struct{ Version, Revision string }

// Inputs are what one build of a scope works from.
type Inputs struct {
	Source *Source
	// Module is the source with the filter. It is given exactly when the
	// scope source names a filter. A module of no bytes is not nil.
	Module  []byte
	Profile *profile.Profile
	Gate    Gate
	// Start starts the workers. A scope source without a filter starts none.
	Start Start
}

// The problems of a build that gives no scope (interface section 9.1).
const (
	CannotBuild = "scope cannot be built"
	DoesNotLoad = "source does not load"
	NoResult    = "no result"
	TimeUp      = "time limit reached"
	Unavailable = "workers unavailable"
)

// The reasons of the problem "scope cannot be built" (interface section 9.3).
const (
	TooManyCases         = "too many cases"
	ValueTooLarge        = "value too large"
	ValueTooDeep         = "value too deep"
	FilterCouldNotDecide = "filter could not decide"
	FilterKeepsNothing   = "filter keeps nothing"
	TooManyPairs         = "too many pairs"
	DocumentTooLarge     = "document too large"
)

// Problem is why a build gave no scope.
type Problem struct {
	Problem string // one of the problems above
	Reason  string // the reason of "scope cannot be built"
	// At is the number of the base input at which the filter could not
	// decide, or whose call had no result. It is -1 for null.
	At int
	// Load holds the fields of "source does not load".
	Load *dialect.LoadError
}

func cannotBuild(reason string, at int) *Problem {
	return &Problem{Problem: CannotBuild, Reason: reason, At: at}
}

func doesNotLoad(step, message string) *Problem {
	return &Problem{Problem: DoesNotLoad, At: -1, Load: &dialect.LoadError{Step: step, Message: message}}
}

// Result is a build that succeeded.
type Result struct {
	// The canonical texts of the documents to store, in the order of step
	// 10. The module, which is not a document, goes after the source.
	Source, Profile, Scope, Record []byte
	ScopeHash, RecordHash          string

	// The numbers of the record of the command.
	Base, Cases, Outcomes int
	Filtered              bool
}

// maxValueDepth is the deepest value that generated code may take or give
// (interface section 5.4).
const maxValueDepth = 32

// Build runs steps 5 to 9 of scope build (interface section 9.3), after the
// end of step 4: a module that the parent refuses for its size or its text
// does not load. It writes nothing anywhere.
//
// A build that ran gives a result or a problem. An error means that Build
// was used wrongly or that the gate found a fault in itself.
func Build(ctx context.Context, in Inputs) (*Result, *Problem, error) {
	src, p := in.Source, in.Profile
	switch {
	case src == nil:
		return nil, nil, errors.New("build: no scope source")
	case p == nil:
		return nil, nil, errors.New("build: no profile")
	case (in.Module != nil) != (src.filter != ""):
		return nil, nil, errors.New("build: a module is given exactly when the scope source names a filter")
	case src.filter != "" && in.Start == nil:
		return nil, nil, errors.New("build: no way to start a worker")
	case !utf8.ValidString(in.Gate.Version) || !utf8.ValidString(in.Gate.Revision):
		return nil, nil, errors.New("build: the version or the revision of the gate is not valid UTF-8")
	}
	sizes := scope.DefaultSizes()

	// The end of step 4.
	if src.filter != "" {
		if len(in.Module) > p.SourceBytes() {
			return nil, doesNotLoad("size", "the source has more bytes than the limit"), nil
		}
		if !utf8.Valid(in.Module) {
			return nil, doesNotLoad("text", "the source is not valid UTF-8"), nil
		}
	}

	// Step 5: the size rules, on the descriptions.
	base, over := src.inputs.Count(uint64(sizes.MaxCases))
	if over {
		return nil, cannotBuild(TooManyCases, -1), nil
	}
	valueBytes := uint64(p.ValueBytes())
	if _, over := src.inputs.LargestSize(valueBytes); over {
		return nil, cannotBuild(ValueTooLarge, -1), nil
	}
	if _, over := src.outcomes.LargestSize(valueBytes); over {
		return nil, cannotBuild(ValueTooLarge, -1), nil
	}
	if src.inputs.LargestDepth() > maxValueDepth || src.outcomes.LargestDepth() > maxValueDepth {
		return nil, cannotBuild(ValueTooDeep, -1), nil
	}

	// Step 6: the filter.
	filter, cases := format.Null(), int(base)
	if src.filter != "" {
		kept, prob, err := runFilter(ctx, filterWork{
			start:      in.Start,
			workers:    min(p.Workers(), int(base)),
			limit:      p.BuildTime(),
			module:     in.Module,
			name:       src.filter,
			inputs:     src.inputs,
			base:       int(base),
			valueBytes: p.ValueBytes(),
		})
		if err != nil || prob != nil {
			return nil, prob, err
		}
		bitText := make([]byte, len(kept))
		cases = 0
		for i, k := range kept {
			bitText[i] = '0'
			if k {
				bitText[i] = '1'
				cases++
			}
		}
		if cases == 0 {
			return nil, cannotBuild(FilterKeepsNothing, -1), nil
		}
		// When every input is kept, the scope has no filter.
		if cases < len(kept) {
			filter = format.MustString(string(bitText))
		}
	}

	// Step 7: N * M, with a product that cannot wrap.
	m, over := src.outcomes.Count(math.MaxUint64)
	hi, lo := bits.Mul64(uint64(cases), m)
	if over || hi != 0 || lo > uint64(sizes.MaxPairs) {
		return nil, cannotBuild(TooManyPairs, -1), nil
	}

	// Step 8: the scope document and the build record.
	inputs, _ := src.value.Get("inputs")
	outcomes, _ := src.value.Get("outcomes")
	scopeDoc := format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("scope")},
		format.Field{Key: "kind", Value: format.MustString(kindFunction)},
		format.Field{Key: "inputs", Value: inputs},
		format.Field{Key: "filter", Value: filter},
		format.Field{Key: "outcomes", Value: outcomes},
	)
	sourceText := format.Canonical(src.value)
	profileText := format.Canonical(p.Value())
	scopeText := format.Canonical(scopeDoc)
	module := format.Null()
	if src.filter != "" {
		module = format.MustString(format.HashBytes(in.Module))
	}
	record := format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("build")},
		format.Field{Key: "made", Value: format.MustString("scope")},
		format.Field{Key: "result", Value: format.MustString(format.HashBytes(scopeText))},
		format.Field{Key: "source", Value: format.MustString(format.HashBytes(sourceText))},
		format.Field{Key: "module", Value: module},
		format.Field{Key: "profile", Value: format.MustString(format.HashBytes(profileText))},
		format.Field{Key: "gate", Value: format.MustRecord(
			format.Field{Key: "version", Value: format.MustString(in.Gate.Version)},
			format.Field{Key: "revision", Value: format.MustString(in.Gate.Revision)},
		)},
	)
	recordText := format.Canonical(record)

	// Step 9: every document that the gate will store fits the default
	// limits of the strict decoder as its canonical text. The decoder itself
	// is the test, so no second count can differ from it.
	for _, text := range [][]byte{sourceText, profileText, scopeText, recordText} {
		fits, err := fitsLimits(text, format.DefaultLimits())
		if err != nil {
			return nil, nil, err
		}
		if !fits {
			return nil, cannotBuild(DocumentTooLarge, -1), nil
		}
	}

	// The scope is read back as any reader reads it, so a fault of this
	// package can never give a scope that does not parse.
	sizes.MaxValueBytes = p.ValueBytes()
	if _, err := scope.ParseFunction(scopeDoc, sizes); err != nil {
		return nil, nil, fmt.Errorf("build: the scope that was built does not parse: %w", err)
	}
	return &Result{
		Source:     sourceText,
		Profile:    profileText,
		Scope:      scopeText,
		Record:     recordText,
		ScopeHash:  format.HashBytes(scopeText),
		RecordHash: format.HashBytes(recordText),
		Base:       int(base),
		Cases:      cases,
		Outcomes:   int(m),
		Filtered:   filter.Kind() != format.KindNull,
	}, nil, nil
}

// fitsLimits tells whether a canonical text decodes under the limits. A text
// that breaks the byte, depth or element limit does not fit. Any other
// refusal of a text that the gate wrote itself is a fault.
func fitsLimits(text []byte, lim format.Limits) (bool, error) {
	_, err := format.Decode(text, lim)
	var derr *format.DecodeError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &derr) && (derr.Rule == "D1" || derr.Rule == "D9" || derr.Rule == "D10"):
		return false, nil
	}
	return false, fmt.Errorf("build: a document that the gate wrote does not decode: %w", err)
}
