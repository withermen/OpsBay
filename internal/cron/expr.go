// Package cron implements a dependency-free 5-field cron expression parser,
// validator and next-fire calculator for the OpsBay scheduled task manager.
//
// Supported syntax (standard Vixie cron):
//
//	field         allowed values
//	-----         --------------
//	minute        0-59
//	hour          0-23
//	day of month  1-31
//	month         1-12 or JAN-DEC
//	day of week   0-6 or SUN-SAT (7 is also accepted as Sunday)
//
// Each field accepts a comma separated list of items, where an item is a
// single value, a range (a-b) or a step over a range or wildcard (*/n, a-b/n).
// When both the day-of-month and day-of-week fields are restricted (neither is
// a bare "*"), a day matches if EITHER field matches — the classic cron rule.
package cron

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidExpression is wrapped by every parse failure.
var ErrInvalidExpression = errors.New("invalid cron expression")

// maxSearchYears bounds how far Next looks for a matching time. An expression
// that cannot fire within this horizon (e.g. "0 0 31 2 *") is reported as an
// error rather than looping.
const maxSearchYears = 5

// Schedule is a parsed cron expression.
type Schedule struct {
	minute, hour, dom, month, dow uint64
	// domRestricted / dowRestricted record whether the field was anything
	// other than a bare "*", which drives the OR semantics on days.
	domRestricted bool
	dowRestricted bool
	normalized    string
}

// String returns the canonical (normalized) expression text.
func (s *Schedule) String() string { return s.normalized }

var monthNames = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var dowNames = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

// Parse parses a 5-field cron expression.
func Parse(expr string) (*Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: expected 5 fields (minute hour day-of-month month day-of-week), got %d",
			ErrInvalidExpression, len(fields))
	}
	s := &Schedule{}
	var err error
	if s.minute, err = parseField(fields[0], 0, 59, nil, "minute"); err != nil {
		return nil, err
	}
	if s.hour, err = parseField(fields[1], 0, 23, nil, "hour"); err != nil {
		return nil, err
	}
	if s.dom, err = parseField(fields[2], 1, 31, nil, "day-of-month"); err != nil {
		return nil, err
	}
	if s.month, err = parseField(fields[3], 1, 12, monthNames, "month"); err != nil {
		return nil, err
	}
	// Day-of-week accepts 7 as an alias for Sunday.
	if s.dow, err = parseField(fields[4], 0, 7, dowNames, "day-of-week"); err != nil {
		return nil, err
	}
	if s.dow&(1<<7) != 0 {
		s.dow |= 1 << 0
		s.dow &^= 1 << 7
	}
	s.domRestricted = fields[2] != "*"
	s.dowRestricted = fields[4] != "*"
	if s.minute == 0 {
		return nil, fmt.Errorf("%w: minute field matches nothing", ErrInvalidExpression)
	}
	s.normalized = strings.Join([]string{
		formatField(s.minute, 0, 59),
		formatField(s.hour, 0, 23),
		formatField(s.dom, 1, 31),
		formatField(s.month, 1, 12),
		formatField(s.dow, 0, 6),
	}, " ")
	return s, nil
}

// parseField parses one cron field into a bitset of matching values.
func parseField(field string, min, max int, names map[string]int, label string) (uint64, error) {
	if field == "" {
		return 0, fmt.Errorf("%w: empty %s field", ErrInvalidExpression, label)
	}
	var bits uint64
	for _, item := range strings.Split(field, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return 0, fmt.Errorf("%w: empty item in %s field", ErrInvalidExpression, label)
		}
		rangePart, stepPart, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepPart)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("%w: invalid step %q in %s field", ErrInvalidExpression, stepPart, label)
			}
			step = n
		}
		var lo, hi int
		if rangePart == "*" {
			lo, hi = min, max
		} else if a, b, isRange := strings.Cut(rangePart, "-"); isRange {
			var err error
			if lo, err = parseValue(a, names, min, max, label); err != nil {
				return 0, err
			}
			if hi, err = parseValue(b, names, min, max, label); err != nil {
				return 0, err
			}
			if lo > hi {
				return 0, fmt.Errorf("%w: range %q is inverted in %s field", ErrInvalidExpression, rangePart, label)
			}
		} else {
			v, err := parseValue(rangePart, names, min, max, label)
			if err != nil {
				return 0, err
			}
			lo, hi = v, v
			if hasStep {
				// "5/15" means "from 5 to the field maximum every 15".
				hi = max
			}
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	if bits == 0 {
		return 0, fmt.Errorf("%w: %s field matches no value", ErrInvalidExpression, label)
	}
	return bits, nil
}

func parseValue(tok string, names map[string]int, min, max int, label string) (int, error) {
	tok = strings.TrimSpace(tok)
	if names != nil {
		if v, ok := names[strings.ToUpper(tok)]; ok {
			return v, nil
		}
	}
	n, err := strconv.Atoi(tok)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not a valid %s value", ErrInvalidExpression, tok, label)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%w: %s value %d out of range %d-%d", ErrInvalidExpression, label, n, min, max)
	}
	return n, nil
}

// formatField renders a bitset back into canonical cron text.
func formatField(bits uint64, min, max int) string {
	var parts []string
	for v := min; v <= max; v++ {
		if bits&(1<<uint(v)) != 0 {
			parts = append(parts, strconv.Itoa(v))
		}
	}
	if len(parts) == max-min+1 {
		return "*"
	}
	return strings.Join(parts, ",")
}

// Matches reports whether the schedule fires at the given minute (seconds and
// sub-second precision are ignored).
func (s *Schedule) Matches(t time.Time) bool {
	if s.minute&(1<<uint(t.Minute())) == 0 {
		return false
	}
	if s.hour&(1<<uint(t.Hour())) == 0 {
		return false
	}
	if s.month&(1<<uint(t.Month())) == 0 {
		return false
	}
	domOK := s.dom&(1<<uint(t.Day())) != 0
	dowOK := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domRestricted && s.dowRestricted {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// Next returns the first minute strictly after `from` at which the schedule
// fires.
func (s *Schedule) Next(from time.Time) (time.Time, error) {
	t := from.Truncate(time.Minute).Add(time.Minute)
	limit := from.AddDate(maxSearchYears, 0, 0)
	for {
		if t.After(limit) {
			return time.Time{}, fmt.Errorf("%w: expression never fires within %d years",
				ErrInvalidExpression, maxSearchYears)
		}
		if s.month&(1<<uint(t.Month())) == 0 {
			// Jump to the first minute of the next month.
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if s.hour&(1<<uint(t.Hour())) == 0 {
			t = t.Truncate(time.Hour).Add(time.Hour)
			continue
		}
		if s.minute&(1<<uint(t.Minute())) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t, nil
	}
}

func (s *Schedule) dayMatches(t time.Time) bool {
	domOK := s.dom&(1<<uint(t.Day())) != 0
	dowOK := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domRestricted && s.dowRestricted {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// NextN returns up to n upcoming fire times after `from`.
func (s *Schedule) NextN(from time.Time, n int) ([]time.Time, error) {
	if n <= 0 {
		n = 5
	}
	out := make([]time.Time, 0, n)
	cursor := from
	for i := 0; i < n; i++ {
		next, err := s.Next(cursor)
		if err != nil {
			if i == 0 {
				return nil, err
			}
			break
		}
		out = append(out, next)
		cursor = next
	}
	return out, nil
}

// Validate reports whether expr is a well-formed, satisfiable cron expression
// and returns the canonical form plus the next few fire times.
func Validate(expr string) (normalized string, next []time.Time, err error) {
	s, err := Parse(expr)
	if err != nil {
		return "", nil, err
	}
	next, err = s.NextN(time.Now().UTC(), 5)
	if err != nil {
		return "", nil, err
	}
	return s.String(), next, nil
}
