// Package profile holds the runtime profile of docs/interface.md section 6:
// the fixed setting under which the gate runs generated code. It starts no
// process, opens no file and reads no clock.
package profile

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	// The interpreter is linked into every program that describes its gate,
	// so the build information of such a program names the interpreter.
	_ "go.starlark.net/starlark"

	"reliance/internal/format"
)

const (
	documentType      = "runtime-profile"
	dialectName       = "reliance-1"
	interpreterModule = "go.starlark.net"
	// unknown stands for the version and the sum of an interpreter that the
	// build information does not name.
	unknown = "unknown"
)

// Profile is a runtime profile that passed the shape test.
type Profile struct {
	value format.Value // the document

	dialect, goVersion, platform, workerPolicy string
	module, version, sum                       string

	steps       uint64
	callMS      int64
	workerBytes uint64
	valueBytes  int
	sourceBytes int
	buildMS     int64
	tabulateMS  int64
	workers     int
}

// Gate describes the gate that asks: the five fields of a profile that must
// equal those of the gate.
type Gate struct {
	Dialect, GoVersion, Platform, WorkerPolicy            string
	InterpreterModule, InterpreterVersion, InterpreterSum string
}

// ThisGate gives the description of the running program.
func ThisGate() Gate {
	info, ok := debug.ReadBuildInfo()
	return describe(info, ok, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

// describe gives the description of a gate from its build information and
// its toolchain. When the build information does not name the interpreter
// module, or names it replaced by another module, the version and the sum
// are unknown. Such a gate fits no profile but its own default.
func describe(info *debug.BuildInfo, ok bool, goVersion, goos, goarch string) Gate {
	g := Gate{
		Dialect:            dialectName,
		GoVersion:          goVersion,
		Platform:           goos + "/" + goarch,
		WorkerPolicy:       "none",
		InterpreterModule:  interpreterModule,
		InterpreterVersion: unknown,
		InterpreterSum:     unknown,
	}
	if goos == "linux" && goarch == "amd64" {
		g.WorkerPolicy = "linux-amd64-1"
	}
	if !ok || info == nil {
		return g
	}
	for _, dep := range info.Deps {
		if dep.Path == interpreterModule && dep.Replace == nil && dep.Version != "" && dep.Sum != "" {
			g.InterpreterVersion, g.InterpreterSum = dep.Version, dep.Sum
		}
	}
	return g
}

// Default gives the default profile of a gate.
func Default(g Gate) *Profile {
	p := &Profile{
		dialect:      g.Dialect,
		goVersion:    g.GoVersion,
		platform:     g.Platform,
		workerPolicy: g.WorkerPolicy,
		module:       g.InterpreterModule,
		version:      g.InterpreterVersion,
		sum:          g.InterpreterSum,
		steps:        1000000,
		callMS:       3000,
		workerBytes:  536870912,
		valueBytes:   65536,
		sourceBytes:  65536,
		buildMS:      600000,
		tabulateMS:   600000,
		workers:      2,
	}
	p.value = p.document()
	return p
}

// document gives the profile as its document.
func (p *Profile) document() format.Value {
	field := func(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }
	number := func(n int64) format.Value { return format.MustInt(n) }
	return format.MustRecord(
		field("format", number(1)),
		field("type", format.MustString(documentType)),
		field("dialect", text(p.dialect)),
		field("interpreter", format.MustRecord(
			field("module", text(p.module)),
			field("version", text(p.version)),
			field("sum", text(p.sum)),
		)),
		field("go", text(p.goVersion)),
		field("platform", text(p.platform)),
		field("worker_policy", text(p.workerPolicy)),
		field("limits", format.MustRecord(
			field("steps", number(int64(p.steps))),
			field("call_ms", number(p.callMS)),
			field("worker_bytes", number(int64(p.workerBytes))),
			field("value_bytes", number(int64(p.valueBytes))),
			field("source_bytes", number(int64(p.sourceBytes))),
		)),
		field("totals", format.MustRecord(
			field("build_ms", number(p.buildMS)),
			field("tabulate_ms", number(p.tabulateMS)),
			field("workers", number(int64(p.workers))),
		)),
	)
}

// text gives a string value. Text that is not valid UTF-8 cannot be in a
// document, so its invalid bytes become question marks. Such a gate then
// fits no profile, not even its own default.
func text(s string) format.Value {
	if v, err := format.String(s); err == nil {
		return v
	}
	return format.MustString(strings.ToValidUTF8(s, "?"))
}

// The ranges of the numbers of a profile (interface section 6).
const (
	maxSteps       = 9007199254740991
	maxCallMS      = 3600000
	maxWorkerBytes = 68719476736
	onlyValueBytes = 65536
	maxSourceBytes = 1048576
	maxTotalMS     = 86400000
	maxWorkers     = 64
)

// Parse applies the shape test of section 6: a document of the type
// runtime-profile with every number in its range. The error is a
// *format.DocError.
func Parse(v format.Value) (*Profile, error) {
	doc, err := format.ReadDocument(v, documentType, "dialect", "interpreter", "go", "platform", "worker_policy", "limits", "totals")
	if err != nil {
		return nil, err
	}
	p := &Profile{value: v}
	if p.dialect, err = doc.String("dialect"); err != nil {
		return nil, err
	}
	interp, err := format.ReadRecord(doc.Value("interpreter"), doc.Path("interpreter"), "module", "version", "sum")
	if err != nil {
		return nil, err
	}
	if p.module, err = interp.String("module"); err != nil {
		return nil, err
	}
	if p.version, err = interp.String("version"); err != nil {
		return nil, err
	}
	if p.sum, err = interp.String("sum"); err != nil {
		return nil, err
	}
	if p.goVersion, err = doc.String("go"); err != nil {
		return nil, err
	}
	if p.platform, err = doc.String("platform"); err != nil {
		return nil, err
	}
	if p.workerPolicy, err = doc.String("worker_policy"); err != nil {
		return nil, err
	}

	limits, err := format.ReadRecord(doc.Value("limits"), doc.Path("limits"), "steps", "call_ms", "worker_bytes", "value_bytes", "source_bytes")
	if err != nil {
		return nil, err
	}
	steps, err := inRange(limits, "steps", 1, maxSteps)
	if err != nil {
		return nil, err
	}
	if p.callMS, err = inRange(limits, "call_ms", 1, maxCallMS); err != nil {
		return nil, err
	}
	workerBytes, err := inRange(limits, "worker_bytes", 1, maxWorkerBytes)
	if err != nil {
		return nil, err
	}
	valueBytes, err := inRange(limits, "value_bytes", onlyValueBytes, onlyValueBytes)
	if err != nil {
		return nil, err
	}
	sourceBytes, err := inRange(limits, "source_bytes", 1, maxSourceBytes)
	if err != nil {
		return nil, err
	}
	p.steps, p.workerBytes = uint64(steps), uint64(workerBytes)
	p.valueBytes, p.sourceBytes = int(valueBytes), int(sourceBytes)

	totals, err := format.ReadRecord(doc.Value("totals"), doc.Path("totals"), "build_ms", "tabulate_ms", "workers")
	if err != nil {
		return nil, err
	}
	if p.buildMS, err = inRange(totals, "build_ms", 1, maxTotalMS); err != nil {
		return nil, err
	}
	if p.tabulateMS, err = inRange(totals, "tabulate_ms", 1, maxTotalMS); err != nil {
		return nil, err
	}
	workers, err := inRange(totals, "workers", 1, maxWorkers)
	if err != nil {
		return nil, err
	}
	p.workers = int(workers)
	return p, nil
}

// inRange gives a field that must be a whole number from lo to hi.
func inRange(f *format.Fields, name string, lo, hi int64) (int64, error) {
	n, err := f.Int(name)
	if err != nil {
		return 0, err
	}
	if n < lo || n > hi {
		return 0, &format.DocError{Rule: "S6", Path: f.Path(name), Detail: fmt.Sprintf("the field %q is not from %d to %d", name, lo, hi)}
	}
	return n, nil
}

// Fits tells whether the five fields equal those of the gate.
func (p *Profile) Fits(g Gate) bool {
	return p.dialect == g.Dialect &&
		p.module == g.InterpreterModule && p.version == g.InterpreterVersion && p.sum == g.InterpreterSum &&
		p.goVersion == g.GoVersion &&
		p.platform == g.Platform &&
		p.workerPolicy == g.WorkerPolicy
}

// Value gives the document.
func (p *Profile) Value() format.Value { return p.value }

// Hash gives the hash of the canonical text of the document.
func (p *Profile) Hash() string { return format.Hash(p.value) }

// Steps gives the step limit of one call.
func (p *Profile) Steps() uint64 { return p.steps }

// CallTime gives the time limit of one call.
func (p *Profile) CallTime() time.Duration { return time.Duration(p.callMS) * time.Millisecond }

// WorkerBytes gives the address space that a worker may add after its start.
func (p *Profile) WorkerBytes() uint64 { return p.workerBytes }

// ValueBytes gives the value size limit.
func (p *Profile) ValueBytes() int { return p.valueBytes }

// SourceBytes gives the source size limit.
func (p *Profile) SourceBytes() int { return p.sourceBytes }

// BuildTime gives the time limit of the work of one build.
func (p *Profile) BuildTime() time.Duration { return time.Duration(p.buildMS) * time.Millisecond }

// TabulateTime gives the time limit of one tabulation of an artifact.
func (p *Profile) TabulateTime() time.Duration { return time.Duration(p.tabulateMS) * time.Millisecond }

// Workers gives the largest number of worker processes of one command at
// one time.
func (p *Profile) Workers() int { return p.workers }
