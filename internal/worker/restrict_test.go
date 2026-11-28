package worker

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"time"
)

// Measuring the address space in step 2 must not make a mapping of
// another thread fail, because the runtime ends the process when one of
// its own mappings fails. The measured size is the one the kernel shows.
// The measurement runs in a fake child, which may change its own limits.
func TestMeasuringTheAddressSpaceLeavesMappingsAlone(t *testing.T) {
	c := spawn(t, os.Args[0], modeArgument, fakeMeasureWhileMapping)
	if status := c.wait(t, 60*time.Second); status != 0 {
		t.Fatalf("exit status %d; standard error:\n%.3000s", status, c.stderr)
	}
	t.Log(strings.TrimSpace(c.stderr.String()))
}

func TestLandlockRights(t *testing.T) {
	tests := []struct {
		version         uintptr
		fs, net, scopes uint64
	}{
		{6, 0xffff, 0x3, 0x3},
		{8, 0xffff, 0x3, 0x3},
		{9, 0x1ffff, 0x3, 0x3},
		{10, 0x1ffff, 0xf, 0x3},
		{11, 0x1ffff, 0xf, 0x3},
		{12, 0x1ffff, 0xf, 0x3},
	}
	for _, tt := range tests {
		got := rightsOf(tt.version)
		if got.handledFS != tt.fs || got.handledNet != tt.net || got.scoped != tt.scopes {
			t.Errorf("version %d: %#x %#x %#x, want %#x %#x %#x", tt.version, got.handledFS, got.handledNet, got.scoped, tt.fs, tt.net, tt.scopes)
		}
	}
}

// The source of the package never passes the Landlock flag that applies a
// rule set to all threads in the kernel. Every use of the number of
// landlock_restrict_self is the first argument of a call of the Go
// runtime's operation for all threads, with the flags as the constant 0.
func TestLandlockThreadByThread(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	calls := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// isNumber tells whether an expression is the call number, by name
		// or as the literal.
		isNumber := func(x ast.Expr) bool {
			switch x := x.(type) {
			case *ast.Ident:
				return x.Name == "sysLandlockRestrictSelf"
			case *ast.BasicLit:
				return x.Kind == token.INT && (x.Value == "446" || strings.EqualFold(x.Value, "0x1be"))
			}
			return false
		}
		seen := map[ast.Expr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				// The declaration of the name.
				for i, id := range n.Names {
					if id.Name == "sysLandlockRestrictSelf" {
						lit, ok := n.Values[i].(*ast.BasicLit)
						if !ok || lit.Value != "446" {
							t.Errorf("%s: sysLandlockRestrictSelf is not 446", fset.Position(id.Pos()))
						}
						seen[id], seen[n.Values[i]] = true, true
					}
				}
			case *ast.CallExpr:
				if len(n.Args) == 0 || !isNumber(n.Args[0]) {
					return true
				}
				name := ""
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
					if pkg, ok := sel.X.(*ast.Ident); ok {
						name = pkg.Name + "." + sel.Sel.Name
					}
				}
				if name != "syscall.AllThreadsSyscall" && name != "syscall.AllThreadsSyscall6" {
					t.Errorf("%s: landlock_restrict_self is called without the operation for all threads", fset.Position(n.Pos()))
					return true
				}
				flags, ok := n.Args[2].(*ast.BasicLit)
				if !ok || flags.Kind != token.INT || flags.Value != "0" {
					t.Errorf("%s: the flags of landlock_restrict_self are not the constant 0", fset.Position(n.Pos()))
				}
				seen[n.Args[0]] = true
				calls++
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			if x, ok := n.(ast.Expr); ok && isNumber(x) && !seen[x] {
				t.Errorf("%s: the number of landlock_restrict_self is used outside a call of it", fset.Position(x.Pos()))
			}
			return true
		})
	}
	if calls != 1 {
		t.Fatalf("%d calls of landlock_restrict_self, want 1", calls)
	}
}
