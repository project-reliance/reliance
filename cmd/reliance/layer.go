package main

import (
	"crypto/rand"
	"errors"
	"io"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/layercmd"
	"reliance/internal/store"
)

// buildTrustPath is the only place the build commands learn where the
// service is and which account runs it. Tests point it elsewhere.
var buildTrustPath = "/etc/reliance/trust.json"

// layerRandom is where layer init takes the 32 bytes of the store
// identity. Tests give it fixed bytes.
var layerRandom io.Reader = rand.Reader

// layerMachine is the machine that layer check looks at. Tests give it a
// machine in memory.
var layerMachine layercmd.Machine = layercmd.Host{}

// runLayerCommand runs the commands of the layer outside the service:
// accept, call, layer init and layer check.
func runLayerCommand(args []string, stdout, stderr io.Writer) int {
	switch args[0] {
	case "accept":
		return runAccept(args[1:], stdout, stderr)
	case "call":
		return runCall(args[1:], stdout, stderr)
	case "layer":
		if len(args) >= 2 && args[1] == "init" {
			return runLayerInit(args[2:], stdout, stderr)
		}
		if len(args) >= 2 && args[1] == "check" {
			return runLayerCheck(args[2:], stdout, stderr)
		}
	}
	say(stderr, "reliance: the command is not known")
	return emit(stdout, stderr, problem("usage"), exitInput)
}

// runLayerInit runs reliance layer init --store PATH as the service
// account: it writes the store identity and an empty registry, and never
// overwrites either (section 22.5).
func runLayerInit(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--store")
	if !ok {
		return usageProblem(stdout, stderr, "layer init")
	}
	dir, hasDir := opts["--store"]
	if !hasDir {
		return usageProblem(stdout, stderr, "layer init")
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, "layer init", errEmptyStorePath)
	}
	s, err := store.Open(clean)
	if err != nil {
		return emitProblem(stdout, stderr, "layer init", err)
	}
	defer s.Close()
	id, err := layer.InitLayer(s, layerRandom)
	if errors.Is(err, layer.ErrLayerExists) {
		say(stderr, "reliance layer init: "+err.Error())
		return emit(stdout, stderr, problem("layer exists"), exitInput)
	}
	if err != nil {
		return emitProblem(stdout, stderr, "layer init", err)
	}
	return emit(stdout, stderr, format.MustRecord(format.Field{Key: "store", Value: format.MustString(id)}), exitDone)
}

// runLayerCheck runs reliance layer check as the administrator. It takes
// no option.
func runLayerCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageProblem(stdout, stderr, "layer check")
	}
	return emitResult(stdout, stderr, "layer check", layercmd.Check(layerMachine))
}

// runAccept runs reliance accept --task PROJECT/TASK@N --source FILE.
func runAccept(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--task", "--source")
	if !ok || len(opts) != 2 || opts["--source"] == "" {
		return usageProblem(stdout, stderr, "accept")
	}
	project, task, revision, ok := layer.ParseRef(opts["--task"])
	if !ok {
		return usageProblem(stdout, stderr, "accept")
	}
	return emitResult(stdout, stderr, "accept", layercmd.Accept(buildTrustPath, project, task, revision, opts["--source"]))
}

// runCall runs reliance call --release H --input FILE.
func runCall(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--release", "--input")
	if !ok || len(opts) != 2 || opts["--input"] == "" || !format.IsHash(opts["--release"]) {
		return usageProblem(stdout, stderr, "call")
	}
	return emitResult(stdout, stderr, "call", layercmd.Call(buildTrustPath, opts["--release"], opts["--input"]))
}

// emitResult explains the result on standard error and writes its record.
// A result that breaks the rule of docs/interface.md section 1.2, a
// problem exactly when the status is not 0, is a fault of the program and
// is never written as a success.
func emitResult(stdout, stderr io.Writer, command string, res layercmd.Result) int {
	_, hasProblem := res.Record.Get("problem")
	if res.Record.Kind() != format.KindRecord || hasProblem != (res.Status != exitDone) {
		say(stderr, "reliance "+command+": a fault inside the program")
		return emit(stdout, stderr, problem("gate fault"), exitFault)
	}
	if res.Note != "" {
		say(stderr, "reliance "+command+": "+res.Note)
	}
	return emit(stdout, stderr, res.Record, res.Status)
}
