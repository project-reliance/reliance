package format

import "fmt"

// Limits bound one input of the strict decoder. Every limit is inclusive.
type Limits struct {
	MaxBytes    int // the most bytes an input may have (D1)
	MaxDepth    int // the deepest nesting an input may have (D9)
	MaxElements int // the most values an input may hold (D10)
}

// DefaultLimits gives the default limits of section 3.
func DefaultLimits() Limits {
	return Limits{MaxBytes: 67108864, MaxDepth: 64, MaxElements: 8000000}
}

// Check reports an error when a limit is below 1. A limit of zero or less
// never means "no limit".
func (l Limits) Check() error {
	switch {
	case l.MaxBytes < 1:
		return fmt.Errorf("byte limit %d is below 1", l.MaxBytes)
	case l.MaxDepth < 1:
		return fmt.Errorf("depth limit %d is below 1", l.MaxDepth)
	case l.MaxElements < 1:
		return fmt.Errorf("element limit %d is below 1", l.MaxElements)
	}
	return nil
}
