package layer

import (
	"fmt"
	"strings"

	"reliance/internal/format"
	"reliance/internal/table"
)

// Check is a check record (section 17): the verdict of one artifact table
// against an agreement, by one gate under one profile.
type Check struct {
	Agreement, Source, ArtifactTable, Profile, Version, Revision, Binary string
	Verdict                                                              format.Value
}

// Receipt is a receipt (section 20.5): a finished check of one source
// against the adopted revision of a task, for one account.
type Receipt struct {
	Project, Task                                           string
	Revision                                                int
	Adoption, Source, ArtifactTable, Check, Binary, Profile string
	Account                                                 uint32
	Verdict                                                 string
}

// Release is a release (section 18), written only by acceptance.
type Release struct {
	Project, Task                           string
	Revision                                int
	Adoption, Receipt, Check, ArtifactTable string
}

// Document gives the check record.
func (c Check) Document() format.Value {
	return document("check",
		field("agreement", text(c.Agreement)),
		field("source", text(c.Source)),
		field("artifact_table", text(c.ArtifactTable)),
		field("verdict", c.Verdict),
		field("profile", text(c.Profile)),
		field("gate", format.MustRecord(
			field("version", text(c.Version)),
			field("revision", text(c.Revision)),
			field("binary", text(c.Binary)),
		)),
	)
}

// Document gives the receipt.
func (r Receipt) Document() format.Value {
	return document("receipt",
		field("project", text(r.Project)),
		field("task", text(r.Task)),
		field("revision", number(int64(r.Revision))),
		field("adoption", text(r.Adoption)),
		field("source", text(r.Source)),
		field("artifact_table", text(r.ArtifactTable)),
		field("check", text(r.Check)),
		field("binary", text(r.Binary)),
		field("profile", text(r.Profile)),
		field("account", number(int64(r.Account))),
		field("verdict", text(r.Verdict)),
	)
}

// Document gives the release.
func (r Release) Document() format.Value {
	return document("release",
		field("project", text(r.Project)),
		field("task", text(r.Task)),
		field("revision", number(int64(r.Revision))),
		field("adoption", text(r.Adoption)),
		field("receipt", text(r.Receipt)),
		field("check", text(r.Check)),
		field("artifact_table", text(r.ArtifactTable)),
	)
}

// isRevision reports whether s is a revision as the command version gives
// it: 40 lowercase hex digits, the same followed by "+dirty", or "unknown".
func isRevision(s string) bool {
	if s == "unknown" {
		return true
	}
	digits, _ := strings.CutSuffix(s, "+dirty")
	if len(digits) != 40 {
		return false
	}
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ParseCheck reads a check record. The verdict must be a verdict record of
// a function check (format 11.5) about the artifact table that the record
// names, and an accepted verdict must have every clause established.
func ParseCheck(v format.Value) (Check, error) {
	f, err := format.ReadDocument(v, "check", "agreement", "source", "artifact_table", "verdict", "profile", "gate")
	if err != nil {
		return Check{}, err
	}
	var c Check
	for _, h := range []struct {
		name string
		to   *string
	}{{"agreement", &c.Agreement}, {"source", &c.Source}, {"artifact_table", &c.ArtifactTable}, {"profile", &c.Profile}} {
		if *h.to, err = f.Hash(h.name); err != nil {
			return Check{}, err
		}
	}
	g, err := format.ReadRecord(f.Value("gate"), f.Path("gate"), "version", "revision", "binary")
	if err != nil {
		return Check{}, err
	}
	if c.Version, err = g.Name("version"); err != nil {
		return Check{}, err
	}
	if c.Revision, err = g.String("revision"); err != nil {
		return Check{}, err
	}
	if !isRevision(c.Revision) {
		return Check{}, badField(g.Path("revision"), "a revision is 40 hex digits, the same with \"+dirty\", or \"unknown\"")
	}
	if c.Binary, err = g.Hash("binary"); err != nil {
		return Check{}, err
	}
	c.Verdict = f.Value("verdict")
	if err := checkVerdict(c.Verdict, "verdict", c.ArtifactTable); err != nil {
		return Check{}, err
	}
	return c, nil
}

// checkVerdict checks the form of a verdict record of a function check.
func checkVerdict(v format.Value, path, artifactTable string) error {
	if v.Kind() != format.KindRecord {
		return &format.DocError{Rule: "S1", Path: path, Detail: "a verdict is a record"}
	}
	name, _ := v.Get("verdict")
	kind, _ := name.AsString()
	var fields []string
	switch kind {
	case "accepted", "rejected":
		fields = []string{"clauses", "covered", "table", "verdict"}
	case "nothing-covered":
		fields = []string{"covered", "table", "verdict"}
	case "malformed":
		fields = []string{"verdict"}
	default:
		return badField(path+".verdict", "not a verdict of a function check")
	}
	f, err := format.ReadRecord(v, path, fields...)
	if err != nil {
		return err
	}
	if kind == "malformed" {
		return nil
	}
	tableHash, err := f.Hash("table")
	if err != nil {
		return err
	}
	if tableHash != artifactTable {
		return badField(f.Path("table"), "the verdict is about another artifact table")
	}
	covered, err := f.Count("covered")
	if err != nil {
		return err
	}
	if kind == "nothing-covered" {
		if covered != 0 {
			return badField(f.Path("covered"), "nothing-covered covers no case")
		}
		return nil
	}
	if covered == 0 {
		return badField(f.Path("covered"), "an accepted or rejected verdict covers a case")
	}
	clauses, err := f.List("clauses")
	if err != nil {
		return err
	}
	if len(clauses) == 0 {
		return badField(f.Path("clauses"), "the first clause is the built-in clause")
	}
	refuted := 0
	for i, cv := range clauses {
		p := fmt.Sprintf("%s[%d]", f.Path("clauses"), i)
		status, err := checkClauseStatus(cv, p)
		if err != nil {
			return err
		}
		if i == 0 {
			if n, _ := cv.Get("name"); !format.Equal(n, format.MustString(table.BuiltIn)) {
				return badField(p+".name", "the first clause is the built-in clause")
			}
		}
		if status == "refuted" {
			refuted++
		}
	}
	switch {
	case kind == "accepted" && refuted != 0:
		return badField(path+".verdict", "an accepted verdict has no refuted clause")
	case kind == "rejected" && refuted == 0:
		return badField(path+".verdict", "a rejected verdict has a refuted clause")
	}
	return nil
}

// checkClauseStatus checks one clause of a verdict and gives its status.
func checkClauseStatus(v format.Value, path string) (string, error) {
	if v.Kind() != format.KindRecord {
		return "", &format.DocError{Rule: "S1", Path: path, Detail: "a clause is a record"}
	}
	st, _ := v.Get("status")
	status, _ := st.AsString()
	switch status {
	case "established":
		f, err := format.ReadRecord(v, path, "name", "status")
		if err != nil {
			return "", err
		}
		_, err = f.Name("name")
		return status, err
	case "refuted":
		f, err := format.ReadRecord(v, path, "count", "first", "name", "status")
		if err != nil {
			return "", err
		}
		if _, err := f.Name("name"); err != nil {
			return "", err
		}
		count, err := f.Count("count")
		if err != nil {
			return "", err
		}
		if count == 0 {
			return "", badField(f.Path("count"), "a refuted clause breaks at least one case")
		}
		_, err = f.Count("first")
		return status, err
	}
	return "", badField(path+".status", "the status of a clause is established or refuted")
}

// ParseReceipt reads a receipt. This stage has revision 1 only, and the
// verdict is accepted or rejected.
func ParseReceipt(v format.Value) (Receipt, error) {
	f, err := format.ReadDocument(v, "receipt", "project", "task", "revision", "adoption", "source",
		"artifact_table", "check", "binary", "profile", "account", "verdict")
	if err != nil {
		return Receipt{}, err
	}
	var r Receipt
	if r.Project, err = readLayerName(f, "project"); err != nil {
		return Receipt{}, err
	}
	if r.Task, err = readLayerName(f, "task"); err != nil {
		return Receipt{}, err
	}
	if r.Revision, err = f.Count("revision"); err != nil {
		return Receipt{}, err
	}
	if r.Revision != 1 {
		return Receipt{}, badField(f.Path("revision"), "this stage has one revision per task")
	}
	for _, h := range []struct {
		name string
		to   *string
	}{{"adoption", &r.Adoption}, {"source", &r.Source}, {"artifact_table", &r.ArtifactTable},
		{"check", &r.Check}, {"binary", &r.Binary}, {"profile", &r.Profile}} {
		if *h.to, err = f.Hash(h.name); err != nil {
			return Receipt{}, err
		}
	}
	if r.Account, err = readAccount(f, "account"); err != nil {
		return Receipt{}, err
	}
	if r.Verdict, err = f.String("verdict"); err != nil {
		return Receipt{}, err
	}
	if r.Verdict != "accepted" && r.Verdict != "rejected" {
		return Receipt{}, badField(f.Path("verdict"), "the verdict of a receipt is accepted or rejected")
	}
	return r, nil
}

// ParseRelease reads a release. Its revision is a whole number of 1 or more.
func ParseRelease(v format.Value) (Release, error) {
	f, err := format.ReadDocument(v, "release", "project", "task", "revision", "adoption", "receipt", "check", "artifact_table")
	if err != nil {
		return Release{}, err
	}
	var r Release
	if r.Project, err = readLayerName(f, "project"); err != nil {
		return Release{}, err
	}
	if r.Task, err = readLayerName(f, "task"); err != nil {
		return Release{}, err
	}
	if r.Revision, err = f.Count("revision"); err != nil {
		return Release{}, err
	}
	if r.Revision < 1 {
		return Release{}, badField(f.Path("revision"), "a revision is 1 or more")
	}
	for _, h := range []struct {
		name string
		to   *string
	}{{"adoption", &r.Adoption}, {"receipt", &r.Receipt}, {"check", &r.Check}, {"artifact_table", &r.ArtifactTable}} {
		if *h.to, err = f.Hash(h.name); err != nil {
			return Release{}, err
		}
	}
	return r, nil
}
