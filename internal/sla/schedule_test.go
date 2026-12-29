package sla

import (
	"testing"
	"time"
)

func mustCompile(t *testing.T, s Schedule) *CompiledSchedule {
	t.Helper()
	cs, wrong := ValidateSchedule(&s)
	if len(wrong) > 0 {
		t.Fatalf("unexpected validation errors: %v", wrong)
	}
	return cs
}

func weekday9to5(tz string, holidays ...Holiday) Schedule {
	var ws []Window
	for d := 1; d <= 5; d++ {
		ws = append(ws, Window{DayOfWeek: d, StartMinute: 9 * 60, EndMinute: 17 * 60})
	}
	return Schedule{Name: "Business", Timezone: tz, Windows: ws, Holidays: holidays}
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestSchedule24x7Nil(t *testing.T) {
	t.Parallel()
	var cs *CompiledSchedule
	start := utc("2026-03-08T05:00:00Z")
	if got := cs.Elapsed(start, start.Add(90*time.Minute)); got != 90*time.Minute {
		t.Fatalf("Elapsed = %v, want 90m", got)
	}
	if got := cs.Add(start, 90*time.Minute); !got.Equal(start.Add(90 * time.Minute)) {
		t.Fatalf("Add = %v, want %v", got, start.Add(90*time.Minute))
	}
	if !cs.IsBusinessTime(start) {
		t.Fatal("24x7 schedule should always be business time")
	}
}

func TestScheduleWeekdaysAndWeekends(t *testing.T) {
	t.Parallel()
	cs := mustCompile(t, weekday9to5("UTC"))

	// Friday 16:00 + 2h -> 1h Fri (16-17) + 1h Mon (09-10) = Mon 10:00.
	fri16 := utc("2026-03-06T16:00:00Z")
	want := utc("2026-03-09T10:00:00Z")
	if got := cs.Add(fri16, 2*time.Hour); !got.Equal(want) {
		t.Fatalf("Add(Fri 16:00, 2h) = %v, want %v", got, want)
	}
	if got := cs.Elapsed(fri16, want); got != 2*time.Hour {
		t.Fatalf("Elapsed = %v, want 2h", got)
	}

	// Exact end-of-day boundary: Fri 09:00 + 8h -> Fri 17:00 (NOT Mon 09:00).
	fri09 := utc("2026-03-06T09:00:00Z")
	fri17 := utc("2026-03-06T17:00:00Z")
	if got := cs.Add(fri09, 8*time.Hour); !got.Equal(fri17) {
		t.Fatalf("Add(Fri 09:00, 8h) = %v, want %v", got, fri17)
	}

	// Opened after hours (Fri 18:00): 0 business time until Monday 09:00.
	fri18 := utc("2026-03-06T18:00:00Z")
	sat12 := utc("2026-03-07T12:00:00Z")
	if got := cs.Elapsed(fri18, sat12); got != 0 {
		t.Fatalf("weekend Elapsed = %v, want 0", got)
	}
	if got := cs.Add(fri18, 30*time.Minute); !got.Equal(utc("2026-03-09T09:30:00Z")) {
		t.Fatalf("Add(Fri 18:00, 30m) = %v, want Mon 09:30", got)
	}
}

func TestScheduleLunchBreakAndWindowMerging(t *testing.T) {
	t.Parallel()
	// Split windows with overlap/adjacency that should merge into [09:00-12:00, 13:00-17:00].
	cs := mustCompile(t, Schedule{
		Name:     "Split",
		Timezone: "UTC",
		Windows: []Window{
			{DayOfWeek: 1, StartMinute: 9 * 60, EndMinute: 11 * 60},
			{DayOfWeek: 1, StartMinute: 10 * 60, EndMinute: 12 * 60},
			{DayOfWeek: 1, StartMinute: 13 * 60, EndMinute: 15 * 60},
			{DayOfWeek: 1, StartMinute: 15 * 60, EndMinute: 17 * 60},
		},
	})
	mon11 := utc("2026-03-09T11:00:00Z")
	// 11:00-12:00 (1h) + lunch skipped + 13:00-14:00 (1h) = 14:00.
	want := utc("2026-03-09T14:00:00Z")
	if got := cs.Add(mon11, 2*time.Hour); !got.Equal(want) {
		t.Fatalf("Add across lunch = %v, want %v", got, want)
	}
	if got := cs.Elapsed(mon11, want); got != 2*time.Hour {
		t.Fatalf("Elapsed across lunch = %v, want 2h", got)
	}
}

func TestScheduleDSTSpringForward(t *testing.T) {
	t.Parallel()
	// America/New_York springs forward on Sunday 2026-03-08:
	// 01:59:59 EST (UTC-5) -> 03:00:00 EDT (UTC-4) at 2026-03-08T07:00:00Z.

	// 1. Standard Mon-Fri 09:00-17:00 America/New_York across the DST weekend.
	ny := mustCompile(t, weekday9to5("America/New_York"))
	// Friday 2026-03-06 16:00 EST = 21:00Z.
	// 2h business time = 1h Fri (16-17 EST) + 1h Mon (09-10 EDT = 13:00Z-14:00Z).
	fri16EST := utc("2026-03-06T21:00:00Z")
	mon10EDT := utc("2026-03-09T14:00:00Z")
	if got := ny.Add(fri16EST, 2*time.Hour); !got.Equal(mon10EDT) {
		t.Fatalf("Add across spring-forward weekend = %v, want %v", got, mon10EDT)
	}
	if got := ny.Elapsed(fri16EST, mon10EDT); got != 2*time.Hour {
		t.Fatalf("Elapsed across spring-forward weekend = %v, want 2h", got)
	}

	// 2. Window spanning the missing hour (Sunday 00:00-05:00 NY):
	// Only 4 real hours exist (00:00-02:00 EST + 03:00-05:00 EDT = 05:00Z..09:00Z).
	nightShift := mustCompile(t, Schedule{
		Name:     "Night",
		Timezone: "America/New_York",
		Windows: []Window{
			{DayOfWeek: 0, StartMinute: 0, EndMinute: 5 * 60},
			{DayOfWeek: 1, StartMinute: 0, EndMinute: 5 * 60},
		},
	})
	sunStart := utc("2026-03-08T05:00:00Z") // 00:00 EST
	sunEnd := utc("2026-03-08T09:00:00Z")   // 05:00 EDT
	if got := nightShift.Elapsed(sunStart, sunEnd); got != 4*time.Hour {
		t.Fatalf("spring-forward 00:00-05:00 Elapsed = %v, want 4h", got)
	}
	// Adding 5h from Sun 00:00 EST consumes 4h on Sunday and 1h on Monday (00:00-01:00 EDT = 04:00Z-05:00Z).
	mon01EDT := utc("2026-03-09T05:00:00Z")
	if got := nightShift.Add(sunStart, 5*time.Hour); !got.Equal(mon01EDT) {
		t.Fatalf("Add(5h) across spring-forward = %v, want %v", got, mon01EDT)
	}
	if got := nightShift.Elapsed(sunStart, mon01EDT); got != 5*time.Hour {
		t.Fatalf("Elapsed inverse = %v, want 5h", got)
	}

	// 3. Window entirely inside the non-existent hour (02:00-03:00 on Sun) yields 0h on spring-forward day.
	gapOnly := mustCompile(t, Schedule{
		Name:     "Gap",
		Timezone: "America/New_York",
		Windows: []Window{
			{DayOfWeek: 0, StartMinute: 2 * 60, EndMinute: 3 * 60},
			{DayOfWeek: 1, StartMinute: 2 * 60, EndMinute: 3 * 60},
		},
	})
	if got := gapOnly.Elapsed(utc("2026-03-08T05:00:00Z"), utc("2026-03-08T12:00:00Z")); got != 0 {
		t.Fatalf("window inside spring-forward gap = %v, want 0", got)
	}
	// 30m starting Sunday falls onto Monday 02:30 EDT (06:30Z).
	if got := gapOnly.Add(utc("2026-03-08T05:00:00Z"), 30*time.Minute); !got.Equal(utc("2026-03-09T06:30:00Z")) {
		t.Fatalf("Add across gap day = %v, want 2026-03-09T06:30:00Z", got)
	}
}

func TestScheduleDSTFallBack(t *testing.T) {
	t.Parallel()
	// America/New_York falls back on Sunday 2026-11-01:
	// 01:59:59 EDT (UTC-4) -> 01:00:00 EST (UTC-5) at 2026-11-01T06:00:00Z.

	// 1. Standard Mon-Fri 09:00-17:00 across fall-back weekend.
	ny := mustCompile(t, weekday9to5("America/New_York"))
	// Friday 2026-10-30 16:00 EDT = 20:00Z.
	// 2h business time = 1h Fri (16-17 EDT) + 1h Mon (09-10 EST = 14:00Z-15:00Z).
	fri16EDT := utc("2026-10-30T20:00:00Z")
	mon10EST := utc("2026-11-02T15:00:00Z")
	if got := ny.Add(fri16EDT, 2*time.Hour); !got.Equal(mon10EST) {
		t.Fatalf("Add across fall-back weekend = %v, want %v", got, mon10EST)
	}
	if got := ny.Elapsed(fri16EDT, mon10EST); got != 2*time.Hour {
		t.Fatalf("Elapsed across fall-back weekend = %v, want 2h", got)
	}

	// 2. Window spanning the repeated hour (Sunday 00:00-05:00 NY):
	// 6 real hours exist (00:00-02:00 EDT [04Z-06Z] + 01:00-05:00 EST [06Z-10Z]).
	nightShift := mustCompile(t, Schedule{
		Name:     "Night",
		Timezone: "America/New_York",
		Windows:  []Window{{DayOfWeek: 0, StartMinute: 0, EndMinute: 5 * 60}},
	})
	sunStart := utc("2026-11-01T04:00:00Z") // 00:00 EDT
	sunEnd := utc("2026-11-01T10:00:00Z")   // 05:00 EST
	if got := nightShift.Elapsed(sunStart, sunEnd); got != 6*time.Hour {
		t.Fatalf("fall-back 00:00-05:00 Elapsed = %v, want 6h", got)
	}
	// Adding 3h from 00:00 EDT (04:00Z) reaches 07:00Z (02:00 EST, after both 1am hours).
	if got := nightShift.Add(sunStart, 3*time.Hour); !got.Equal(utc("2026-11-01T07:00:00Z")) {
		t.Fatalf("Add(3h) across fall-back = %v, want 2026-11-01T07:00:00Z", got)
	}

	// 3. Window covering just the repeated hour (01:00-02:00) has 2 real hours.
	repeatOnly := mustCompile(t, Schedule{
		Name:     "Repeat",
		Timezone: "America/New_York",
		Windows:  []Window{{DayOfWeek: 0, StartMinute: 1 * 60, EndMinute: 2 * 60}},
	})
	if got := repeatOnly.Elapsed(utc("2026-11-01T04:00:00Z"), utc("2026-11-01T10:00:00Z")); got != 2*time.Hour {
		t.Fatalf("repeated hour Elapsed = %v, want 2h", got)
	}
}

func TestScheduleFractionalOffsetsAndHolidays(t *testing.T) {
	t.Parallel()
	// Asia/Kolkata is UTC+05:30; Pacific/Chatham is UTC+12:45/+13:45.
	ist := mustCompile(t, weekday9to5("Asia/Kolkata"))
	// 09:00 IST = 03:30Z, 17:00 IST = 11:30Z.
	if got := ist.Add(utc("2026-04-06T03:30:00Z"), 4*time.Hour); !got.Equal(utc("2026-04-06T07:30:00Z")) {
		t.Fatalf("IST Add = %v, want 07:30Z", got)
	}

	chatham := mustCompile(t, weekday9to5("Pacific/Chatham"))
	// 2026-04-06 is Monday after NZ/Chatham fall-back (2026-04-05), offset +12:45.
	// 09:00 CHAST = 2026-04-05T20:15:00Z; +2h = 2026-04-05T22:15:00Z.
	if got := chatham.Add(utc("2026-04-05T20:15:00Z"), 2*time.Hour); !got.Equal(utc("2026-04-05T22:15:00Z")) {
		t.Fatalf("Chatham Add = %v, want 2026-04-05T22:15:00Z", got)
	}

	// Holidays in America/Los_Angeles (UTC-8 in Dec/Jan):
	// Annual New Year's Day (01-01) and one-off holiday (2026-12-31).
	la := mustCompile(t, weekday9to5("America/Los_Angeles",
		Holiday{Date: "2026-12-31", Name: "Year-end shutdown", Annual: false},
		Holiday{Date: "2020-01-01", Name: "New Year's Day", Annual: true},
	))
	// Wed 2026-12-30 16:00 PST (= 2026-12-31T00:00:00Z — already Dec 31 in UTC, but Dec 30 in LA!).
	// 1h remains on Wed Dec 30 (16:00-17:00 PST = 00:00Z-01:00Z).
	// Thu Dec 31 is holiday, Fri Jan 1 is annual holiday, Sat/Sun weekend.
	// Next business hour is Mon 2027-01-04 09:00-10:00 PST (= 17:00Z-18:00Z).
	wed16PST := utc("2026-12-31T00:00:00Z")
	mon10PST := utc("2027-01-04T18:00:00Z")
	if got := la.Add(wed16PST, 2*time.Hour); !got.Equal(mon10PST) {
		t.Fatalf("Add across timezone-boundary & annual holidays = %v, want %v", got, mon10PST)
	}
	if got := la.Elapsed(wed16PST, mon10PST); got != 2*time.Hour {
		t.Fatalf("Elapsed across holidays = %v, want 2h", got)
	}
}

func TestScheduleValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		sched Schedule
		field string
	}{
		{"empty name", Schedule{Timezone: "UTC", Windows: []Window{{1, 540, 1020}}}, "name"},
		{"bad tz", Schedule{Name: "X", Timezone: "Mars/Olympus", Windows: []Window{{1, 540, 1020}}}, "timezone"},
		{"local tz rejected", Schedule{Name: "X", Timezone: "Local", Windows: []Window{{1, 540, 1020}}}, "timezone"},
		{"no windows", Schedule{Name: "X", Timezone: "UTC"}, "windows"},
		{"inverted window", Schedule{Name: "X", Timezone: "UTC", Windows: []Window{{1, 1020, 540}}}, "windows.0.endMinute"},
		{"bad weekday", Schedule{Name: "X", Timezone: "UTC", Windows: []Window{{7, 540, 1020}}}, "windows.0.dayOfWeek"},
		{"bad holiday date", Schedule{Name: "X", Timezone: "UTC", Windows: []Window{{1, 540, 1020}}, Holidays: []Holiday{{Date: "2026-02-30"}}}, "holidays.0.date"},
		{"duplicate holiday", Schedule{Name: "X", Timezone: "UTC", Windows: []Window{{1, 540, 1020}}, Holidays: []Holiday{{Date: "2026-12-25"}, {Date: "2026-12-25"}}}, "holidays.1.date"},
		{"duplicate annual", Schedule{Name: "X", Timezone: "UTC", Windows: []Window{{1, 540, 1020}}, Holidays: []Holiday{{Date: "2025-01-01", Annual: true}, {Date: "2026-01-01", Annual: true}}}, "holidays.1.date"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := tc.sched
			_, wrong := ValidateSchedule(&s)
			if wrong[tc.field] == "" {
				t.Fatalf("expected error on %q, got %v", tc.field, wrong)
			}
		})
	}
}

func TestScheduleOpensAgain(t *testing.T) {
	s := Schedule{Name: "Mondays", Timezone: "UTC", Windows: []Window{{1, 540, 1020}}}
	for d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == 2024; d = d.AddDate(0, 0, 7) {
		s.Holidays = append(s.Holidays, Holiday{Date: d.Format(time.DateOnly)})
	}
	c, wrong := ValidateSchedule(&s)
	if len(wrong) > 0 {
		t.Fatalf("holidays of one year close a schedule for good: %v", wrong)
	}
	if got, want := c.Add(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Hour), time.Date(2025, 1, 6, 10, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Add = %v, want %v", got, want)
	}
	s.Holidays = nil
	for d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == 2024; d = d.AddDate(0, 0, 1) {
		s.Holidays = append(s.Holidays, Holiday{Date: d.Format(time.DateOnly), Annual: true})
	}
	if _, wrong := ValidateSchedule(&s); wrong["holidays"] == "" {
		t.Error("a schedule with a holiday on each day is accepted")
	}
}

func TestReaches(t *testing.T) {
	minute, wrong := ValidateSchedule(&Schedule{Name: "A minute", Timezone: "UTC", Windows: []Window{{1, 0, 1}}})
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if !minute.Reaches(now, 10*time.Minute) || minute.Reaches(now, 365*24*time.Hour) {
		t.Error("a minute a week is enough for ten minutes and not for a year")
	}
	if !(*CompiledSchedule)(nil).Reaches(now, 365*24*time.Hour) {
		t.Error("around the clock is always enough")
	}
}
