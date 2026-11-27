package main

import (
	"io"
	"runtime"
	"strings"

	"reliance/internal/format"
)

// gateVersion is the version of the gate.
const gateVersion = "0.1.0-dev"

// revision is the stamp of the source that the gate was built from. The
// build sets it at link time from scripts/revision.sh. A build without a
// stamp keeps unknown.
var revision = "unknown"

func runVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageProblem(stdout, stderr, "version")
	}
	return emit(stdout, stderr, versionRecord(runtime.Version(), revision), exitDone)
}

// versionRecord gives the record of docs/interface.md section 3.1. The
// revision is the stamp when it is 40 lowercase hex digits, with or without
// +dirty, and unknown in every other case.
func versionRecord(goVersion, stamp string) format.Value {
	shown := "unknown"
	if isLowerHex40(strings.TrimSuffix(stamp, "+dirty")) {
		shown = stamp
	}
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "go", Value: textValue(goVersion)},
		format.Field{Key: "interpreter", Value: format.MustString("none")},
		format.Field{Key: "revision", Value: format.MustString(shown)},
		format.Field{Key: "version", Value: format.MustString(gateVersion)},
	)
}

func isLowerHex40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// textValue gives a string value, with the empty string in place of text
// that is not valid UTF-8.
func textValue(s string) format.Value {
	v, err := format.String(s)
	if err != nil {
		return format.MustString("")
	}
	return v
}
