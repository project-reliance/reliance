package agreement

import (
	"fmt"

	"reliance/internal/scope"
	"reliance/internal/table"
)

// AdoptionRule names the first adoption rule that the agreement breaks, and
// the first case in listing order that breaks it; Rule is 0 when all hold.
type AdoptionRule struct {
	Rule int
	Case int // -1 when the rule is not about one case
}

// CheckAdoption applies the four adoption rules for a function agreement
// without permissions, in this order:
//  1. every covered case has at least one allowed outcome;
//  2. every decision in force agrees with the tables, and the case of every
//     Later decision in force is open;
//  3. no covered case has more than one allowed outcome;
//  4. at least one case is covered.
func CheckAdoption(t *table.FunctionTables, cov *table.Coverage, sc *scope.Function, inForce []Decision) AdoptionRule {
	for i := range sc.Cases() {
		if !cov.Open(i) && t.AllowedCount(i) == 0 {
			return AdoptionRule{Rule: 1, Case: i}
		}
	}

	// The decisions are in log order, so the smallest breaking case is
	// searched over all of them.
	broken, first := false, 0
	for _, d := range inForce {
		if Agrees(t, sc, d) && (d.Kind != Later || cov.Open(d.Case)) {
			continue
		}
		if !broken || d.Case < first {
			broken, first = true, d.Case
		}
	}
	if broken {
		return AdoptionRule{Rule: 2, Case: first}
	}

	if free := Freedom(t, cov, sc); len(free) > 0 {
		return AdoptionRule{Rule: 3, Case: free[0]}
	}
	if cov.Covered() == 0 {
		return AdoptionRule{Rule: 4, Case: -1}
	}
	return AdoptionRule{Rule: 0, Case: -1}
}

// CoverageLine gives the line of the adoption printout, exactly
// "N of M cases can be called, K are open and will be refused"
// with N covered, M all cases and K open, as plain numbers.
func CoverageLine(cov *table.Coverage, sc *scope.Function) string {
	covered := cov.Covered()
	return fmt.Sprintf("%d of %d cases can be called, %d are open and will be refused", covered, sc.Cases(), sc.Cases()-covered)
}
