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

// Tabulate tabulates the artifact source artifact over the scope sc. It
// loads the source once in one runner of the role artifact and calls run(x)
// for every case in case order, under the deadline of the profile for a
// tabulation. A call with no result stops it, and then no table is given.
//
// A tabulation that succeeds gives the artifact table and its build record,
// whose source is the scope and whose module is the artifact source.
func Tabulate(ctx context.Context, start Start, p *profile.Profile, gate Identity,
	sc *scope.Function, artifact []byte) (artifactTable, record format.Value, prob *Problem, err error) {
	if err := checkCommon(start, p, gate); err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	if sc == nil {
		return format.Value{}, format.Value{}, nil, errors.New("tabulate: no scope")
	}
	outcomes := make([]format.Value, sc.Cases())
	work := func(s *session) *Problem {
		for i := range outcomes {
			o, ok := s.call("run", sc.Input(i))
			if !ok {
				return noResult()
			}
			outcomes[i] = o.Record()
		}
		return nil
	}
	needs := []dialect.Need{{Name: "run", Params: 1}}
	if prob := runOne(ctx, start, p, RoleArtifact, p.TabulateTime(), artifact, needs, work); prob != nil {
		return format.Value{}, format.Value{}, prob, nil
	}
	artifactTable = format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("function-artifact-table")},
		format.Field{Key: "scope", Value: format.MustString(sc.Hash())},
		format.Field{Key: "outcomes", Value: format.List(outcomes)},
	)
	// The table is read back as any reader would read it, so a fault of
	// this package can never give a table that does not parse.
	sizes := scope.DefaultSizes()
	sizes.MaxValueBytes = p.ValueBytes()
	if _, err := table.ParseFunctionArtifact(artifactTable, sc, sizes); err != nil {
		return format.Value{}, format.Value{}, nil, fmt.Errorf("tabulate: the artifact table is not well formed: %w", err)
	}
	record, err = buildRecord("artifact-table", format.Hash(artifactTable), sc.Hash(), format.HashBytes(artifact), p, gate)
	if err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	return artifactTable, record, nil, nil
}

// Verdict runs the exact check of a function and returns its verdict
// record. It is table.CheckFunction after the three documents are parsed
// over the scope; a document that does not parse, or does not fit the
// others, is an error.
func Verdict(sc *scope.Function, tables, coverage, artifactTable format.Value) (format.Value, error) {
	if sc == nil {
		return format.Value{}, errors.New("tabulate: no scope")
	}
	t, err := table.ParseFunctionTables(tables, sc)
	if err != nil {
		return format.Value{}, fmt.Errorf("tabulate: the tables: %w", err)
	}
	cov, err := table.ParseCoverage(coverage, t.Hash(), sc.Cases())
	if err != nil {
		return format.Value{}, fmt.Errorf("tabulate: the coverage: %w", err)
	}
	a, err := table.ParseFunctionArtifact(artifactTable, sc, scope.DefaultSizes())
	if err != nil {
		return format.Value{}, fmt.Errorf("tabulate: the artifact table: %w", err)
	}
	return table.CheckFunction(sc, t, cov, a), nil
}
