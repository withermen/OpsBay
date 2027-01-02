package cron

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func mustParse(t *testing.T, expr string) *Schedule {
	t.Helper()
	s, err := Parse(expr)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", expr, err)
	}
	return s
}

func TestParseValidExpressions(t *testing.T) {
	cases := []struct {
		expr string
		norm string
	}{
		{"* * * * *", "* * * * *"},
		{"*/5 * * * *", "0,5,10,15,20,25,30,35,40,45,50,55 * * * *"},
		{"0 3 * * *", "0 3 * * *"},
		{"0,30 9-17 * * 1-5", "0,30 9,10,11,12,13,14,15,16,17 * * 1,2,3,4,5"},
		{"0 0 1 JAN *", "0 0 1 1 *"},
		{"0 0 * * SUN", "0 0 * * 0"},
		{"0 0 * * 7", "0 0 * * 0"},
		{"15 4 * * MON-FRI", "15 4 * * 1,2,3,4,5"},
		{"0 0 1,15 * *", "0 0 1,15 * *"},
		// A full-range day-of-month collapses back to "*".
		{"0 0 1-31 * *", "0 0 * * *"},
		{"  */10   *  *  *  *  ", "0,10,20,30,40,50 * * * *"},
		{"5/15 * * * *", "5,20,35,50 * * * *"},
	}
	for _, tc := range cases {
		s := mustParse(t, tc.expr)
		if s.String() != tc.norm {
			t.Errorf("Parse(%q).String() = %q, want %q", tc.expr, s.String(), tc.norm)
		}
	}
}

func TestParseInvalidExpressions(t *testing.T) {
	cases := []string{
		"",
		"* * * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"abc * * * *",
		"5-1 * * * *",
		"* * * FOO *",
		"1,,2 * * * *",
	}
	for _, expr := range cases {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", expr)
		} else if !errors.Is(err, ErrInvalidExpression) {
			t.Errorf("Parse(%q) error %v does not wrap ErrInvalidExpression", expr, err)
		}
	}
}

func TestNextEveryMinute(t *testing.T) {
	s := mustParse(t, "* * * * *")
	from := time.Date(2027, 3, 4, 10, 15, 30, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2027, 3, 4, 10, 16, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestNextDaily(t *testing.T) {
	s := mustParse(t, "30 2 * * *")
	from := time.Date(2027, 3, 4, 2, 31, 0, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2027, 3, 5, 2, 30, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestNextRollsOverMonthAndYear(t *testing.T) {
	s := mustParse(t, "0 0 1 * *")
	from := time.Date(2027, 12, 15, 8, 0, 0, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestNextStepExpression(t *testing.T) {
	s := mustParse(t, "*/15 * * * *")
	from := time.Date(2027, 3, 4, 10, 16, 0, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2027, 3, 4, 10, 30, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestNextWeekday(t *testing.T) {
	// 2027-03-04 is a Thursday; next Monday is 2027-03-08.
	s := mustParse(t, "0 6 * * 1")
	from := time.Date(2027, 3, 4, 7, 0, 0, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2027, 3, 8, 6, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestNextSundayAliasSeven(t *testing.T) {
	s := mustParse(t, "0 0 * * 7")
	from := time.Date(2027, 3, 4, 0, 0, 0, 0, time.UTC) // Thursday
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if next.Weekday() != time.Sunday {
		t.Errorf("Next weekday = %v, want Sunday", next.Weekday())
	}
}

// When both day-of-month and day-of-week are restricted, cron fires when
// EITHER matches.
func TestDayOfMonthOrDayOfWeek(t *testing.T) {
	s := mustParse(t, "0 0 13 * 5") // the 13th OR any Friday
	// 2027-03-04 is a Thursday, so the next match is Friday 2027-03-05.
	from := time.Date(2027, 3, 4, 1, 0, 0, 0, time.UTC)
	next, err := s.Next(from)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2027, 3, 5, 0, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
	if !s.Matches(time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)) {
		t.Error("expected the 13th to match via day-of-month")
	}
	// 2027-03-11 is a Thursday and not the 13th, so it must not match.
	if s.Matches(time.Date(2027, 3, 11, 0, 0, 0, 0, time.UTC)) {
		t.Error("2027-03-11 (Thursday, not the 13th) should not match")
	}
}

func TestMatches(t *testing.T) {
	s := mustParse(t, "0 3 * * *")
	if !s.Matches(time.Date(2027, 3, 4, 3, 0, 0, 0, time.UTC)) {
		t.Error("expected 03:00 to match")
	}
	if s.Matches(time.Date(2027, 3, 4, 3, 1, 0, 0, time.UTC)) {
		t.Error("expected 03:01 not to match")
	}
	if s.Matches(time.Date(2027, 3, 4, 4, 0, 0, 0, time.UTC)) {
		t.Error("expected 04:00 not to match")
	}
}

func TestNextN(t *testing.T) {
	s := mustParse(t, "0 * * * *")
	from := time.Date(2027, 3, 4, 10, 30, 0, 0, time.UTC)
	next, err := s.NextN(from, 3)
	if err != nil {
		t.Fatalf("NextN: %v", err)
	}
	if len(next) != 3 {
		t.Fatalf("NextN returned %d times, want 3", len(next))
	}
	wants := []time.Time{
		time.Date(2027, 3, 4, 11, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 4, 12, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 4, 13, 0, 0, 0, time.UTC),
	}
	for i, w := range wants {
		if !next[i].Equal(w) {
			t.Errorf("next[%d] = %v, want %v", i, next[i], w)
		}
	}
}

// An expression that can never fire (31 February) must error rather than loop.
func TestImpossibleExpressionErrors(t *testing.T) {
	s := mustParse(t, "0 0 31 2 *")
	from := time.Date(2027, 3, 4, 0, 0, 0, 0, time.UTC)
	if _, err := s.Next(from); err == nil {
		t.Fatal("expected an error for an unsatisfiable schedule")
	}
}

func TestValidate(t *testing.T) {
	norm, next, err := Validate("*/30 * * * *")
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if norm != "0,30 * * * *" {
		t.Errorf("normalized = %q", norm)
	}
	if len(next) != 5 {
		t.Errorf("expected 5 next runs, got %d", len(next))
	}
	if _, _, err := Validate("nope"); err == nil {
		t.Error("expected an error for an invalid expression")
	}
}

func TestInvalidErrorMentionsField(t *testing.T) {
	_, err := Parse("0 99 * * *")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "hour") {
		t.Errorf("error %q should mention the offending field", err)
	}
}
