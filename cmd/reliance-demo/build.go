package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"reliance/internal/format"
)

// writeWorkFile writes a file that the build account reads: in the work
// folder, readable by every account, never over a file that is there.
func (d *driver) writeWorkFile(name string, data []byte) (string, error) {
	path := filepath.Join(d.work, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}

// playBuild plays the protected build: reliance accept and reliance call
// as the build account, each stopping the story on any status other than
// the one the story gives.
func (d *driver) playBuild(b *buildScript) error {
	for i, st := range b.steps {
		d.begin(b.account, st.note)
		var args []string
		var sourceHash string
		switch st.command {
		case "accept":
			data, err := d.p.example(st.source)
			if err != nil {
				return d.stopAt(b.account, st.command, err)
			}
			path, err := d.writeWorkFile(st.source, data)
			if err != nil {
				return d.stopAt(b.account, st.command, err)
			}
			sourceHash = format.HashBytes(data)
			args = []string{"accept", "--task", b.task, "--source", path}
		case "call":
			if d.p.release == "" {
				return d.stopAt(b.account, st.command, errors.New("no release has been accepted yet"))
			}
			input, err := fill(st.input, d.p)
			if err != nil {
				return d.stopAt(b.account, st.command, err)
			}
			path, err := d.writeWorkFile(fmt.Sprintf("input-%d.json", i+1), append(format.Canonical(input), '\n'))
			if err != nil {
				return d.stopAt(b.account, st.command, err)
			}
			args = []string{"call", "--release", d.p.release, "--input", path}
		}
		record, status, err := d.runCommand(b.account, args)
		if err != nil {
			return d.stopAt(b.account, st.command, err)
		}
		if status != st.status {
			return d.stopAt(b.account, st.command, differs("the command ended with status %d and the record %s, the story says status %d", status, show(record), st.status))
		}
		if err := check(record, st.expect, d.p); err != nil {
			return d.stopAt(b.account, st.command, err)
		}
		switch st.command {
		case "accept":
			if err := d.keepRelease(st.source, sourceHash, record); err != nil {
				return d.stopAt(b.account, st.command, err)
			}
		case "call":
			input, _ := fill(st.input, d.p)
			d.calls = append(d.calls, format.MustRecord(
				format.Field{Key: "input", Value: input},
				format.Field{Key: "status", Value: format.MustInt(int64(status))},
				format.Field{Key: "record", Value: record},
			))
		}
	}
	return nil
}

// buildDone checks that the build kept a release and ran every call step
// of its script, so the story ends as told only when the build did what
// the script says.
func (d *driver) buildDone(b *buildScript) error {
	calls := 0
	for _, st := range b.steps {
		if st.command == "call" {
			calls++
		}
	}
	switch {
	case d.p.release == "" || d.build.Kind() != format.KindRecord:
		return errors.New("the build kept no release")
	case len(d.calls) != calls:
		return fmt.Errorf("the build ran %d of its %d calls", len(d.calls), calls)
	}
	return nil
}

// keepRelease checks the record of a successful accept and keeps its
// release for the calls and the summary. The release must name the receipt
// of a submission of these bytes that the story saw accepted; a release of
// other bytes is not the release of this source.
func (d *driver) keepRelease(source, sourceHash string, record format.Value) error {
	releaseValue, _ := record.Get("release")
	release, _ := releaseValue.AsString()
	doc, _ := record.Get("document")
	if !format.IsHash(release) || format.Hash(doc) != release {
		return errors.New("the release is not the hash of its document")
	}
	receipt, _ := doc.Get("receipt")
	named, _ := receipt.AsString()
	var submittedBy format.Value
	matched := false
	for _, s := range d.submissions {
		h, _ := s.Get("source_hash")
		v, _ := s.Get("verdict")
		r, _ := s.Get("receipt")
		if format.IsHash(named) && format.Equal(h, format.MustString(sourceHash)) &&
			format.Equal(v, format.MustString("accepted")) && format.Equal(r, receipt) {
			submittedBy, _ = s.Get("account")
			matched = true
			break
		}
	}
	if !matched {
		return fmt.Errorf("the release of %s names the receipt %s, which is not the receipt of an accepted submission of that source", source, show(receipt))
	}
	d.p.release = release
	d.build = format.MustRecord(
		format.Field{Key: "source", Value: format.MustString(source)},
		format.Field{Key: "source_hash", Value: format.MustString(sourceHash)},
		format.Field{Key: "submitted_by", Value: submittedBy},
		format.Field{Key: "receipt", Value: receipt},
		format.Field{Key: "release", Value: releaseValue},
		format.Field{Key: "document", Value: doc},
	)
	return nil
}

// runCommand runs one build command to its end and gives its one record
// and its exit status. A command that does not end within its deadline is
// killed.
func (d *driver) runCommand(account string, args []string) (format.Value, int, error) {
	d.command(account, relianceProgram, args)
	proc, err := d.r.Start(account, relianceProgram, args)
	if err != nil {
		return format.Value{}, 0, err
	}
	proc.Stdin.Close()
	out := newOutput(proc.Stdout)
	data, rerr := out.rest(commandTime, maxRecord)
	out.drain()
	status, stderr, werr := waitWithin(proc, endTime)
	d.t.logLines(account, "record", string(data))
	d.t.logLines(account, "stderr", stderr)
	d.t.log(account, "exit status", fmt.Sprint(status))
	switch {
	case rerr != nil:
		proc.Kill()
		return format.Value{}, status, fmt.Errorf("the command did not end: %v", rerr)
	case werr != nil:
		return format.Value{}, status, fmt.Errorf("the command did not end: %v", werr)
	}
	line, rest, found := bytes.Cut(data, []byte("\n"))
	if !found || len(rest) > 0 {
		return format.Value{}, status, fmt.Errorf("the command wrote %d bytes, not one record on one line", len(data))
	}
	lim := format.DefaultLimits()
	lim.MaxBytes = maxRecord
	record, err := format.Decode(line, lim)
	if err != nil || record.Kind() != format.KindRecord {
		return format.Value{}, status, fmt.Errorf("the record of the command does not read: %v", err)
	}
	// Section 1: a problem field exactly when the status is not 0.
	if _, hasProblem := record.Get("problem"); hasProblem != (status != 0) {
		return format.Value{}, status, fmt.Errorf("the command ended with status %d and the record %s", status, show(record))
	}
	return record, status, nil
}
