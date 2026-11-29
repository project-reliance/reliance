package main

import (
	"errors"
	"fmt"
	"io"

	"reliance/internal/format"
	"reliance/internal/profile"
)

// maxProfileBytes is the limit of the file of --profile (docs/interface.md
// section 9.2).
const maxProfileBytes = 4096

// defaultProfile gives the default profile of this gate (section 6).
func defaultProfile() *profile.Profile {
	return profile.Default(profile.ThisGate())
}

// runProfileDefault is the command of section 9.5.
func runProfileDefault(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageProblem(stdout, stderr, "profile default")
	}
	p := defaultProfile()
	return emit(stdout, stderr, format.MustRecord(
		format.Field{Key: "hash", Value: format.MustString(p.Hash())},
		format.Field{Key: "profile", Value: p.Value()},
	), exitDone)
}

// commandProfile gives the profile of a command that runs code: the
// default, or the one in the file of --profile when the option was given.
// A profile from a file is tested in two steps: first its shape, then that
// it describes this gate (section 6).
func commandProfile(path string, given bool) (*profile.Profile, error) {
	if !given {
		return defaultProfile(), nil
	}
	data, err := readInput(path, maxProfileBytes)
	if err != nil {
		return nil, inputFailure("--profile", err)
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return nil, notValid("--profile", err)
	}
	p, err := profile.Parse(v)
	if err != nil {
		return nil, notValid("--profile", err)
	}
	if !p.Fits(profile.ThisGate()) {
		return nil, &failure{record: problem("profile does not fit this gate"), status: exitInput,
			detail: "the profile describes another gate"}
	}
	return p, nil
}

// failure is a problem of stage 2 whose record and exit status are known
// (section 9.1).
type failure struct {
	record format.Value
	status int
	detail string // an explanation for people
}

func (f *failure) Error() string { return f.detail }

// withOption gives the record of a problem with the field option.
func withOption(reason, option string) format.Value {
	return format.MustRecord(
		format.Field{Key: "option", Value: format.MustString(option)},
		format.Field{Key: "problem", Value: format.MustString(reason)},
	)
}

// inputFailure gives the problem of an input file that could not be read.
// An error that is not about the file itself is a machine failure.
func inputFailure(option string, err error) error {
	if !errors.Is(err, errInputFile) {
		return err
	}
	return &failure{record: withOption("input file cannot be used", option), status: exitInput,
		detail: fmt.Sprintf("the file of %s: %v", option, err)}
}

// notValid gives the problem of an input file that does not hold a
// document of the needed type.
func notValid(option string, err error) error {
	return &failure{record: withOption("document is not valid", option), status: exitInput,
		detail: fmt.Sprintf("the file of %s: %v", option, err)}
}
