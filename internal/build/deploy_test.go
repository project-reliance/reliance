package build

import (
	"bytes"
	"context"
	"os"
	"testing"

	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

// deployScopeHash is the scope that the agreement sources of the deploy
// window example name.
const deployScopeHash = "3d4783dc1c1b3087b40b62fb6215a411476d3e69d983047d1b45cc4fabd3d1c3"

// The scope source of the deploy window example builds into the scope that
// its agreement sources name, without a module and without a worker.
func TestDeployWindowScopeSource(t *testing.T) {
	data, err := os.ReadFile("../../examples/deploy-window/scope.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		t.Fatalf("scope.json: %v", err)
	}
	src, err := ParseSource(v)
	if err != nil {
		t.Fatalf("scope.json: %v", err)
	}
	if src.Filter() != "" {
		t.Fatalf("scope.json names the filter %q, want none", src.Filter())
	}
	p := profile.Default(profile.ThisGate())
	res, prob, err := Build(context.Background(), Inputs{Source: src, Profile: p, Gate: exampleIdentity})
	if err != nil || prob != nil {
		t.Fatalf("Build = %v, %+v", err, prob)
	}
	if res.ScopeHash != deployScopeHash {
		t.Fatalf("the scope has the hash %s, want %s", res.ScopeHash, deployScopeHash)
	}
	if format.HashBytes(res.Scope) != deployScopeHash || !bytes.Equal(res.Source, format.Canonical(v)) {
		t.Fatal("the stored bytes are not the scope and the source")
	}
	if res.Base != 2016 || res.Cases != 2016 || res.Outcomes != 2 || res.Filtered {
		t.Fatalf("base %d, cases %d, outcomes %d, filtered %v; want 2016, 2016, 2, false", res.Base, res.Cases, res.Outcomes, res.Filtered)
	}
	sv, err := format.Decode(res.Scope, format.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	sc, err := scope.ParseFunction(sv, scope.DefaultSizes())
	if err != nil {
		t.Fatal(err)
	}
	// Case 82 is the first question of the example: an engineer on Monday
	// without a freeze at 17:00.
	want := format.MustRecord(
		format.Field{Key: "day", Value: format.MustString("Mon")},
		format.Field{Key: "freeze", Value: format.Bool(false)},
		format.Field{Key: "role", Value: format.MustString("engineer")},
		format.Field{Key: "time", Value: format.MustString("17:00")},
	)
	if got := sc.Input(82); !format.Equal(got, want) {
		t.Fatalf("case 82 is %s, want %s", format.Canonical(got), format.Canonical(want))
	}
}
