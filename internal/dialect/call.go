package dialect

import (
	"errors"

	"go.starlark.net/starlark"

	"reliance/internal/format"
)

// The messages of the panics for a call that breaks the promise of the
// caller. Such a call is a fault of the gate, not of the source, so it
// does not become an outcome.
const (
	messageNotNeeded = "dialect: a call of a function that is not one of the needs given to Load"
	messageArguments = "dialect: a call with another number of arguments than the need has parameters"
)

// mustFunction gives the needed function with the name. It panics when the
// name was not among the needs given to Load, or when the number of
// arguments is not the number of parameters of the need.
func (m *Module) mustFunction(name string, args int) *starlark.Function {
	fn, ok := m.funcs[name]
	if !ok {
		panic(messageNotNeeded)
	}
	if fn.NumParams() != args {
		panic(messageArguments)
	}
	return fn
}

// Call runs one function on arguments and gives the outcome of interface
// section 5.5. The function must be one of the needs given to Load.
func (m *Module) Call(name string, args ...format.Value) format.Outcome {
	return m.outcome(m.mustFunction(name, len(args)), args)
}

// CallPair runs a function that must give a pair. When kind is the value
// kind, first and second are the two values. Otherwise both are null.
func (m *Module) CallPair(name string, args ...format.Value) (kind format.OutcomeKind, first, second format.Value) {
	fn := m.mustFunction(name, len(args))
	// No panic of the interpreter leaves the package.
	defer func() {
		if recover() != nil {
			kind, first, second = format.OutcomeFault, format.Null(), format.Null()
		}
	}()
	result, kind, _ := m.call(fn, args)
	if kind != format.OutcomeValue {
		return kind, format.Null(), format.Null()
	}
	// A pair is a list or a tuple of exactly two items. Each item is turned
	// into a value by its own walk, with its own size count, the first item
	// first.
	var items [2]starlark.Value
	switch x := result.(type) {
	case *starlark.List:
		if x.Len() != 2 {
			return format.OutcomeFault, format.Null(), format.Null()
		}
		items = [2]starlark.Value{x.Index(0), x.Index(1)}
	case starlark.Tuple:
		if len(x) != 2 {
			return format.OutcomeFault, format.Null(), format.Null()
		}
		items = [2]starlark.Value{x[0], x[1]}
	default:
		return format.OutcomeFault, format.Null(), format.Null()
	}
	var values [2]format.Value
	for i, item := range items {
		v, k := walk(item, m.lim.ValueBytes)
		if k != format.OutcomeValue {
			return k, format.Null(), format.Null()
		}
		values[i] = v
	}
	return format.OutcomeValue, values[0], values[1]
}

// Decide runs a predicate. decided is false when it could not decide: the
// outcome is not of kind value, or the value is neither true nor false.
func (m *Module) Decide(name string, args ...format.Value) (result, decided bool) {
	o := m.outcome(m.mustFunction(name, len(args)), args)
	if o.Kind != format.OutcomeValue {
		return false, false
	}
	return o.Value.AsBool()
}

// outcome runs fn and turns its result into an outcome by the walk.
func (m *Module) outcome(fn *starlark.Function, args []format.Value) (o format.Outcome) {
	// No panic of the interpreter leaves the package.
	defer func() {
		if recover() != nil {
			o = format.Outcome{Kind: format.OutcomeFault}
		}
	}()
	result, kind, _ := m.call(fn, args)
	if kind != format.OutcomeValue {
		return format.Outcome{Kind: kind}
	}
	v, kind := walk(result, m.lim.ValueBytes)
	if kind != format.OutcomeValue {
		return format.Outcome{Kind: kind}
	}
	return format.Outcome{Kind: format.OutcomeValue, Value: v}
}

// call runs fn on new frozen arguments in a new thread. It gives the result
// with the kind value when the function returned, or else the kind of the
// outcome, and the steps that the thread counted. The step limit is known
// only from the flag that OnMaxSteps sets, and the gate's fail only from
// its own error, found through the errors of the interpreter.
func (m *Module) call(fn *starlark.Function, args []format.Value) (starlark.Value, format.OutcomeKind, uint64) {
	tuple := make(starlark.Tuple, len(args))
	for i, a := range args {
		tuple[i] = toProgram(a)
	}
	tuple.Freeze()
	r := newRun(m.lim.Steps)
	result, err := starlark.Call(r.thread, fn, tuple, nil)
	steps := r.thread.ExecutionSteps()
	switch {
	case r.reached:
		return nil, format.OutcomeLimit, steps
	case err == nil:
		return result, format.OutcomeValue, steps
	case errors.Is(err, errFail):
		return nil, format.OutcomeError, steps
	}
	return nil, format.OutcomeFault, steps
}

// toProgram gives a new value of a program for a value (interface section
// 5.4). A record becomes a dict whose keys were put in in ascending order.
func toProgram(v format.Value) starlark.Value {
	switch v.Kind() {
	case format.KindBool:
		b, _ := v.AsBool()
		return starlark.Bool(b)
	case format.KindInt:
		n, _ := v.AsInt()
		return starlark.MakeInt64(n)
	case format.KindString:
		s, _ := v.AsString()
		return starlark.String(s)
	case format.KindList:
		items, _ := v.AsList()
		elems := make([]starlark.Value, len(items))
		for i, item := range items {
			elems[i] = toProgram(item)
		}
		return starlark.NewList(elems)
	case format.KindRecord:
		fields, _ := v.AsRecord()
		d := starlark.NewDict(len(fields))
		for _, f := range fields {
			// SetKey fails only on a frozen dict or a key without a hash.
			// The dict is new and every key is a string.
			_ = d.SetKey(starlark.String(f.Key), toProgram(f.Value))
		}
		return d
	}
	return starlark.None
}
