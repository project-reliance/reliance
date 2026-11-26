package store

import (
	"testing"
	"time"
)

func TestParseTimeTable(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{
		{"2026-12-01T14:02:00Z", true},
		{"2024-02-29T23:59:59Z", true},
		{"0001-01-01T00:00:00Z", true},
		{"9999-12-31T23:59:59Z", true},
		{"2026-02-29T00:00:00Z", false},
		{"2026-02-30T00:00:00Z", false},
		{"2026-13-01T00:00:00Z", false},
		{"2026-12-01T24:00:00Z", false},
		{"2026-12-01T14:60:00Z", false},
		{"2026-12-01T14:02:60Z", false},
		{"0000-01-01T00:00:00Z", false},
		{"2026-12-01T14:02:00.5Z", false},
		{"2026-12-01 14:02:00Z", false},
		{"2026-12-01T14:02:00+00:00", false},
		{"2026-12-01T14:02:00z", false},
		{"2026-12-1T14:02:00Z", false},
		{"2026-12-01T14:02Z", false},
		{" 2026-12-01T14:02:00Z", false},
	}
	for _, c := range cases {
		got, ok := ParseTime(c.in)
		if ok != c.ok {
			t.Errorf("ParseTime(%q) ok = %v; want %v", c.in, ok, c.ok)
			continue
		}
		if ok && got.Location() != time.UTC {
			t.Errorf("ParseTime(%q) is not in UTC", c.in)
		}
	}
	got, _ := ParseTime("2026-12-01T14:02:00Z")
	if want := time.Date(2026, 12, 1, 14, 2, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("ParseTime gave %v; want %v", got, want)
	}
}

func TestFormatTimeDropsFraction(t *testing.T) {
	tm := time.Date(2026, 12, 1, 14, 2, 0, 900_000_000, time.UTC)
	if got := FormatTime(tm); got != "2026-12-01T14:02:00Z" {
		t.Errorf("FormatTime = %q", got)
	}
}

func TestFormatTimeUsesUTC(t *testing.T) {
	zone := time.FixedZone("ahead", 2*60*60)
	tm := time.Date(2026, 12, 1, 16, 2, 0, 900_000_000, zone)
	if got := FormatTime(tm); got != "2026-12-01T14:02:00Z" {
		t.Errorf("FormatTime = %q", got)
	}
}

func TestParseFormatTimeRoundTrip(t *testing.T) {
	times := []time.Time{
		time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999_999_999, time.UTC),
		time.Date(2024, 2, 29, 12, 30, 45, 0, time.UTC),
		time.Date(2026, 12, 1, 14, 2, 0, 500, time.UTC),
		time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2000, 6, 15, 8, 9, 10, 0, time.FixedZone("behind", -5*60*60)),
		time.Date(1999, 12, 31, 23, 59, 59, 1, time.UTC),
		time.Date(2100, 3, 1, 0, 0, 1, 0, time.FixedZone("ahead", 9*60*60)),
		time.Date(1600, 2, 29, 5, 5, 5, 0, time.UTC),
		time.Date(2038, 1, 19, 3, 14, 8, 0, time.UTC),
	}
	for _, tm := range times {
		got, ok := ParseTime(FormatTime(tm))
		want := tm.UTC().Truncate(time.Second)
		if !ok || !got.Equal(want) {
			t.Errorf("ParseTime(FormatTime(%v)) = %v, %v; want %v", tm, got, ok, want)
		}
	}
}
