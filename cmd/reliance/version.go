package main

import (
	"io"
	"runtime"
	"runtime/debug"

	"reliance/internal/format"
)

// gateVersion is the version of the gate.
const gateVersion = "0.1.0-dev"

func runVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageProblem(stdout, stderr, "version")
	}
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	return emit(stdout, stderr, versionRecord(runtime.Version(), settings), exitDone)
}

// versionRecord gives the record of docs/interface.md section 3.1. The
// revision is the recorded commit, with +dirty when the source held
// changes, or unknown when the build recorded no commit of 40 hex digits.
func versionRecord(goVersion string, settings []debug.BuildSetting) format.Value {
	revision, modified := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if !isLowerHex40(revision) {
		revision = "unknown"
	} else if modified {
		revision += "+dirty"
	}
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "go", Value: textValue(goVersion)},
		format.Field{Key: "interpreter", Value: format.MustString("none")},
		format.Field{Key: "revision", Value: format.MustString(revision)},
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
