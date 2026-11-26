package scope

import "testing"

func TestDefaultSizes(t *testing.T) {
	want := Sizes{MaxCases: 100000, MaxPairs: 5000000, MaxValueBytes: 65536, MaxMonitorStates: 1000, MaxCombinations: 200000}
	if got := DefaultSizes(); got != want {
		t.Fatalf("default sizes %+v, want %+v", got, want)
	}
	if err := DefaultSizes().Check(); err != nil {
		t.Fatal(err)
	}
}

func TestSizesCheck(t *testing.T) {
	if err := (Sizes{}).Check(); err == nil {
		t.Fatal("the zero sizes passed the check")
	}
	for i := range 5 {
		s := DefaultSizes()
		switch i {
		case 0:
			s.MaxCases = 0
		case 1:
			s.MaxPairs = -1
		case 2:
			s.MaxValueBytes = 0
		case 3:
			s.MaxMonitorStates = 0
		case 4:
			s.MaxCombinations = 0
		}
		if err := s.Check(); err == nil {
			t.Fatalf("sizes %+v passed the check", s)
		}
	}
	one := Sizes{1, 1, 1, 1, 1}
	if err := one.Check(); err != nil {
		t.Fatalf("limits of 1: %v", err)
	}
}
