package scope

import (
	"errors"
	"fmt"
)

// Sizes holds the limits that scopes and tables are tested against
// (section 14). Every limit is inclusive.
type Sizes struct {
	MaxCases         int // 100000
	MaxPairs         int // 5000000
	MaxValueBytes    int // 65536
	MaxMonitorStates int // 1000
	MaxCombinations  int // 200000
}

// DefaultSizes gives the default limits of section 14.
func DefaultSizes() Sizes {
	return Sizes{
		MaxCases:         100000,
		MaxPairs:         5000000,
		MaxValueBytes:    65536,
		MaxMonitorStates: 1000,
		MaxCombinations:  200000,
	}
}

// Check reports an error when a limit is below 1. A limit of zero or less
// never means "no limit".
func (s Sizes) Check() error {
	switch {
	case s.MaxCases < 1:
		return fmt.Errorf("case limit %d is below 1", s.MaxCases)
	case s.MaxPairs < 1:
		return fmt.Errorf("pair limit %d is below 1", s.MaxPairs)
	case s.MaxValueBytes < 1:
		return fmt.Errorf("value size limit %d is below 1", s.MaxValueBytes)
	case s.MaxMonitorStates < 1:
		return fmt.Errorf("monitor state limit %d is below 1", s.MaxMonitorStates)
	case s.MaxCombinations < 1:
		return fmt.Errorf("combination limit %d is below 1", s.MaxCombinations)
	}
	return nil
}

// ErrTooLarge is wrapped by every error that reports a passed size rule or
// limit.
var ErrTooLarge = errors.New("a size limit was passed")
