// Package sla manages service level targets, business-hour schedules, holidays,
// pause/resume accounting, and warning/breach evaluation.
package sla

import (
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // Embed IANA time zone database for minimal containers and tests.
	"unicode/utf8"
)

const (
	maxScheduleName = 100
	maxHolidayName  = 100
	maxWindows      = 200
	maxHolidays     = 500
	maxSearchYears  = 200
	// A target must end within this many years, or its schedule is hardly ever open.
	maxTargetYears = 20
)

// Window is one weekly business-hours span in a schedule's time zone.
// DayOfWeek uses time.Weekday numbering: 0 = Sunday .. 6 = Saturday.
// StartMinute is 0..1439 and EndMinute is 1..1440 with StartMinute < EndMinute.
type Window struct {
	DayOfWeek   int `json:"dayOfWeek"`
	StartMinute int `json:"startMinute"`
	EndMinute   int `json:"endMinute"`
}

// Holiday is a calendar date in a schedule's time zone that has no business hours.
// When Annual is true, the month and day recur every year (Feb 29 matches leap years).
type Holiday struct {
	Date   string `json:"date"`
	Name   string `json:"name,omitempty"`
	Annual bool   `json:"annual,omitempty"`
}

// Schedule defines weekly business hours, holidays, and an IANA time zone.
type Schedule struct {
	ID       string    `json:"id,omitempty"`
	Name     string    `json:"name"`
	Timezone string    `json:"timezone"`
	Windows  []Window  `json:"windows"`
	Holidays []Holiday `json:"holidays"`
}

type monthDay struct {
	month time.Month
	day   int
}

type dateKey struct {
	year  int
	month time.Month
	day   int
}

type interval struct {
	start, end time.Time
}

// CompiledSchedule is a validated, normalized schedule ready for fast
// deterministic calendar math. A nil CompiledSchedule represents 24x7 UTC.
type CompiledSchedule struct {
	loc      *time.Location
	byDay    [7][]Window
	exact    map[dateKey]bool
	annual   map[monthDay]bool
	timezone string
}

// ValidateSchedule checks and normalizes a Schedule, returning field-level
// validation errors if invalid, or a ready CompiledSchedule on success.
func ValidateSchedule(s *Schedule) (*CompiledSchedule, map[string]string) {
	wrong := map[string]string{}
	s.Name = strings.TrimSpace(s.Name)
	if n := utf8.RuneCountInString(s.Name); n == 0 || n > maxScheduleName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxScheduleName)
	}
	s.Timezone = strings.TrimSpace(s.Timezone)
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	var loc *time.Location
	if s.Timezone == "Local" {
		wrong["timezone"] = "Choose an IANA time zone such as UTC or America/New_York."
	} else {
		var err error
		loc, err = time.LoadLocation(s.Timezone)
		if err != nil {
			wrong["timezone"] = "Enter a valid IANA time zone such as UTC or America/New_York."
		}
	}
	if len(s.Windows) == 0 {
		wrong["windows"] = "Add at least one business-hours window."
	} else if len(s.Windows) > maxWindows {
		wrong["windows"] = fmt.Sprintf("Enter at most %d windows.", maxWindows)
	}
	var byDay [7][]Window
	for i, w := range s.Windows {
		switch {
		case w.DayOfWeek < 0 || w.DayOfWeek > 6:
			wrong[fmt.Sprintf("windows.%d.dayOfWeek", i)] = "Choose a day from Sunday (0) to Saturday (6)."
		case w.StartMinute < 0 || w.StartMinute > 1439:
			wrong[fmt.Sprintf("windows.%d.startMinute", i)] = "Enter a start time between 00:00 and 23:59."
		case w.EndMinute < 1 || w.EndMinute > 1440:
			wrong[fmt.Sprintf("windows.%d.endMinute", i)] = "Enter an end time between 00:01 and 24:00."
		case w.EndMinute <= w.StartMinute:
			wrong[fmt.Sprintf("windows.%d.endMinute", i)] = "End time must be after start time."
		default:
			byDay[w.DayOfWeek] = append(byDay[w.DayOfWeek], w)
		}
	}
	if len(s.Holidays) > maxHolidays {
		wrong["holidays"] = fmt.Sprintf("Enter at most %d holidays.", maxHolidays)
	}
	exact := map[dateKey]bool{}
	annual := map[monthDay]bool{}
	seenExact := map[dateKey]bool{}
	seenAnnual := map[monthDay]bool{}
	for i := range s.Holidays {
		h := &s.Holidays[i]
		h.Date = strings.TrimSpace(h.Date)
		h.Name = strings.TrimSpace(h.Name)
		if utf8.RuneCountInString(h.Name) > maxHolidayName {
			wrong[fmt.Sprintf("holidays.%d.name", i)] = fmt.Sprintf("Enter at most %d characters.", maxHolidayName)
		}
		d, err := time.Parse(time.DateOnly, h.Date)
		if err != nil || d.Format(time.DateOnly) != h.Date {
			wrong[fmt.Sprintf("holidays.%d.date", i)] = "Enter a date as YYYY-MM-DD."
			continue
		}
		if h.Annual {
			mk := monthDay{d.Month(), d.Day()}
			if seenAnnual[mk] {
				wrong[fmt.Sprintf("holidays.%d.date", i)] = "This annual holiday is listed twice."
				continue
			}
			seenAnnual[mk] = true
			annual[mk] = true
		} else {
			dk := dateKey{d.Year(), d.Month(), d.Day()}
			if seenExact[dk] {
				wrong[fmt.Sprintf("holidays.%d.date", i)] = "This holiday is listed twice."
				continue
			}
			seenExact[dk] = true
			exact[dk] = true
		}
	}
	if len(wrong) > 0 {
		return nil, wrong
	}
	// Normalize and merge overlapping/adjacent windows per weekday.
	for d := range 7 {
		byDay[d] = mergeWindows(byDay[d])
	}
	cs := &CompiledSchedule{
		loc:      loc,
		byDay:    byDay,
		exact:    exact,
		annual:   annual,
		timezone: s.Timezone,
	}
	// Over the years, every date falls on every weekday, and holidays of one year
	// end. So only a holiday on each date closes a schedule for good.
	if len(annual) == 366 {
		wrong["holidays"] = "A schedule must leave at least one working day open."
		return nil, wrong
	}
	return cs, nil
}

// Compile compiles a persisted or snapshotted schedule. A nil Schedule compiles
// to a nil *CompiledSchedule (24x7 UTC).
func Compile(s *Schedule) (*CompiledSchedule, error) {
	if s == nil {
		return nil, nil
	}
	copy := *s
	copy.Windows = slices.Clone(s.Windows)
	copy.Holidays = slices.Clone(s.Holidays)
	cs, wrong := ValidateSchedule(&copy)
	if len(wrong) > 0 {
		for k, v := range wrong {
			return nil, fmt.Errorf("invalid schedule (%s): %s", k, v)
		}
	}
	return cs, nil
}

func mergeWindows(ws []Window) []Window {
	if len(ws) <= 1 {
		return ws
	}
	slices.SortFunc(ws, func(a, b Window) int {
		if a.StartMinute != b.StartMinute {
			return a.StartMinute - b.StartMinute
		}
		return a.EndMinute - b.EndMinute
	})
	merged := []Window{ws[0]}
	for _, w := range ws[1:] {
		last := &merged[len(merged)-1]
		if w.StartMinute <= last.EndMinute {
			if w.EndMinute > last.EndMinute {
				last.EndMinute = w.EndMinute
			}
		} else {
			merged = append(merged, w)
		}
	}
	return merged
}

// Timezone returns the IANA time zone name ("UTC" for 24x7 nil schedules).
func (c *CompiledSchedule) Timezone() string {
	if c == nil {
		return "UTC"
	}
	return c.timezone
}

func (c *CompiledSchedule) isHoliday(year int, month time.Month, day int) bool {
	return c.exact[dateKey{year, month, day}] || c.annual[monthDay{month, day}]
}

// dayIntervals returns sorted, non-overlapping UTC intervals during which the
// wall clock in c.loc shows (year, month, day) within a configured business
// window. Uses ZoneBounds() so spring-forward gaps, fall-back repeats, and
// midnight or fractional-hour offset transitions are exact.
func (c *CompiledSchedule) dayIntervals(year int, month time.Month, day int) []interval {
	if c.isHoliday(year, month, day) {
		return nil
	}
	wd := time.Date(year, month, day, 12, 0, 0, 0, time.UTC).Weekday()
	windows := c.byDay[wd]
	if len(windows) == 0 {
		return nil
	}
	refMidnight := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	bracketStart := refMidnight.Add(-24 * time.Hour)
	bracketEnd := refMidnight.Add(48 * time.Hour)

	type seg struct {
		start, end time.Time
		offset     time.Duration
	}
	var segs []seg
	for cursor := bracketStart; cursor.Before(bracketEnd); {
		local := cursor.In(c.loc)
		_, offSec := local.Zone()
		_, segEnd := local.ZoneBounds()
		end := bracketEnd
		if !segEnd.IsZero() && segEnd.Before(end) {
			end = segEnd
		}
		if !end.After(cursor) {
			end = bracketEnd
		}
		segs = append(segs, seg{start: cursor, end: end, offset: time.Duration(offSec) * time.Second})
		cursor = end
	}

	var raw []interval
	for _, w := range windows {
		wStart := time.Duration(w.StartMinute) * time.Minute
		wEnd := time.Duration(w.EndMinute) * time.Minute
		for _, s := range segs {
			a := refMidnight.Add(wStart - s.offset)
			b := refMidnight.Add(wEnd - s.offset)
			if a.Before(s.start) {
				a = s.start
			}
			if b.After(s.end) {
				b = s.end
			}
			if b.After(a) {
				raw = append(raw, interval{start: a, end: b})
			}
		}
	}
	return mergeIntervals(raw)
}

func mergeIntervals(ivs []interval) []interval {
	if len(ivs) <= 1 {
		return ivs
	}
	slices.SortFunc(ivs, func(a, b interval) int {
		if c := a.start.Compare(b.start); c != 0 {
			return c
		}
		return a.end.Compare(b.end)
	})
	out := []interval{ivs[0]}
	for _, iv := range ivs[1:] {
		last := &out[len(out)-1]
		if !iv.start.After(last.end) {
			if iv.end.After(last.end) {
				last.end = iv.end
			}
		} else {
			out = append(out, iv)
		}
	}
	return out
}

// intervalsInRange returns sorted, disjoint business UTC intervals clipped to [start, end).
func (c *CompiledSchedule) intervalsInRange(start, end time.Time) []interval {
	if !end.After(start) {
		return nil
	}
	sLoc := start.In(c.loc)
	eLoc := end.In(c.loc)
	first := time.Date(sLoc.Year(), sLoc.Month(), sLoc.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	last := time.Date(eLoc.Year(), eLoc.Month(), eLoc.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)

	var clipped []interval
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		y, m, day := d.Date()
		for _, iv := range c.dayIntervals(y, m, day) {
			a, b := iv.start, iv.end
			if a.Before(start) {
				a = start
			}
			if b.After(end) {
				b = end
			}
			if b.After(a) {
				clipped = append(clipped, interval{start: a, end: b})
			}
		}
	}
	return mergeIntervals(clipped)
}

// Elapsed returns the exact business duration elapsed within [start, end).
// Returns 0 if !end.After(start). For a nil schedule (24x7), returns end.Sub(start).
func (c *CompiledSchedule) Elapsed(start, end time.Time) time.Duration {
	start, end = start.UTC(), end.UTC()
	if !end.After(start) {
		return 0
	}
	if c == nil {
		return end.Sub(start)
	}
	var total time.Duration
	for _, iv := range c.intervalsInRange(start, end) {
		total += iv.end.Sub(iv.start)
	}
	return total
}

// Add returns the earliest UTC instant u >= start such that Elapsed(start, u) == d.
// If d <= 0, returns start.UTC(). For a nil schedule (24x7), returns start.UTC().Add(d).
func (c *CompiledSchedule) Add(start time.Time, d time.Duration) time.Time {
	start = start.UTC()
	if d <= 0 {
		return start
	}
	if c == nil {
		return start.Add(d)
	}
	remaining := d
	const chunk = 7 * 24 * time.Hour
	cursor := start
	// No target that was saved gets there: see Reaches.
	limit := start.AddDate(maxSearchYears, 0, 0)
	for cursor.Before(limit) {
		next := cursor.Add(chunk)
		for _, iv := range c.intervalsInRange(cursor, next) {
			span := iv.end.Sub(iv.start)
			if remaining <= span {
				return iv.start.Add(remaining).UTC()
			}
			remaining -= span
		}
		cursor = next
	}
	return limit.UTC()
}

// Reaches says whether a target of length d that starts now ends within
// maxTargetYears. Hours that are open for a minute a week, for example, would
// need thousands of years.
func (c *CompiledSchedule) Reaches(now time.Time, d time.Duration) bool {
	if c == nil {
		return true
	}
	var open time.Duration
	for from, limit := now.UTC(), now.UTC().AddDate(maxTargetYears, 0, 0); from.Before(limit); {
		next := from.AddDate(0, 1, 0)
		if open += c.Elapsed(from, next); open >= d {
			return true
		}
		from = next
	}
	return false
}

// IsBusinessTime reports whether instant t falls inside a business window (non-holiday).
func (c *CompiledSchedule) IsBusinessTime(t time.Time) bool {
	if c == nil {
		return true
	}
	t = t.UTC()
	local := t.In(c.loc)
	for _, iv := range c.dayIntervals(local.Year(), local.Month(), local.Day()) {
		if !t.Before(iv.start) && t.Before(iv.end) {
			return true
		}
	}
	return false
}
