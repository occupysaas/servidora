package sla

import (
	"testing"
)

func TestLifecycleResponseAchievedAndWarning(t *testing.T) {
	t.Parallel()
	sched := weekday9to5("UTC")
	snap := Snapshot{
		Name:            "P1 Response (1h)",
		TargetType:      TypeResponse,
		DurationSeconds: 3600,
		WarningPercent:  75, // 45m
		Schedule:        &sched,
	}

	// Attached at Monday 09:00 UTC -> warning at 09:45, planned end at 10:00.
	start := utc("2026-03-09T09:00:00Z")
	st, err := Attach(snap, start, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StageInProgress || !st.Active {
		t.Fatalf("initial stage = %s active = %v", st.Stage, st.Active)
	}
	if !st.WarningTime.Equal(utc("2026-03-09T09:45:00Z")) {
		t.Fatalf("WarningTime = %v, want 09:45Z", st.WarningTime)
	}
	if !st.PlannedEndTime.Equal(utc("2026-03-09T10:00:00Z")) {
		t.Fatalf("PlannedEndTime = %v, want 10:00Z", st.PlannedEndTime)
	}

	// At 09:44:59: warning NOT reached yet.
	live, err := Project(snap, st, utc("2026-03-09T09:44:59Z"))
	if err != nil {
		t.Fatal(err)
	}
	if live.WarningReached || live.HasBreached {
		t.Fatalf("at 09:44:59 expected no warning/breach, got %+v", live)
	}

	// At 09:45:00: warning reached, still not breached.
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-09T09:45:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	if !st.WarningReached || st.HasBreached || st.Stage != StageInProgress {
		t.Fatalf("at 09:45:00 got %+v", st)
	}
	if st.BusinessPercentage != 75 {
		t.Fatalf("percentage = %v, want 75", st.BusinessPercentage)
	}

	// Responded at exact 10:00:00 boundary -> Achieved (not breached).
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-09T10:00:00Z"), StopMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StageAchieved || st.Active || st.HasBreached {
		t.Fatalf("stop at exact deadline got %+v", st)
	}
	if !st.EndTime.Equal(utc("2026-03-09T10:00:00Z")) {
		t.Fatalf("EndTime = %v, want 10:00Z", st.EndTime)
	}
}

func TestLifecyclePauseResumeAcrossWeekendAndDST(t *testing.T) {
	t.Parallel()
	// America/New_York Mon-Fri 09:00-17:00 with Monday holiday on 2026-03-09.
	sched := weekday9to5("America/New_York", Holiday{Date: "2026-03-09", Name: "Company Day"})
	snap := Snapshot{
		Name:            "P2 Resolution (4h)",
		TargetType:      TypeResolution,
		DurationSeconds: 4 * 3600,
		WarningPercent:  75, // 3h
		Schedule:        &sched,
	}

	// Friday 2026-03-06 14:00 EST (19:00Z): 3h left on Fri (14-17), Mon is holiday ->
	// 4h target planned end is Tue 2026-03-10 10:00 EDT (14:00Z)!
	// Warning (3h) is Fri 17:00 EST (22:00Z).
	fri14EST := utc("2026-03-06T19:00:00Z")
	st, err := Attach(snap, fri14EST, false)
	if err != nil {
		t.Fatal(err)
	}
	if !st.PlannedEndTime.Equal(utc("2026-03-10T14:00:00Z")) {
		t.Fatalf("initial PlannedEndTime = %v, want Tue 10:00 EDT (14:00Z)", st.PlannedEndTime)
	}

	// Pause at Fri 15:00 EST (20:00Z): 1h business elapsed, 3h remaining.
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-06T20:00:00Z"), PauseMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StagePaused || !st.Active || st.PlannedEndTime != nil || st.BusinessDuration != 3600 {
		t.Fatalf("after pause got %+v", st)
	}

	// Resume at Tue 2026-03-10 10:00 EDT (14:00Z) — after DST spring-forward + holiday!
	// Business time paused = 2h Fri (15-17 EST) + 0h Sat/Sun/Mon(holiday) + 1h Tue (09-10 EDT) = 3h.
	// Remaining target = 3h -> new PlannedEndTime = Tue 13:00 EDT (17:00Z), Warning (2h more) = Tue 12:00 EDT (16:00Z).
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-10T14:00:00Z"), PauseMatch: false})
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StageInProgress || st.PauseTime != nil {
		t.Fatalf("after resume got %+v", st)
	}
	if st.BusinessPauseDur != 3*3600 {
		t.Fatalf("BusinessPauseDur = %d, want 10800 (3h)", st.BusinessPauseDur)
	}
	if !st.WarningTime.Equal(utc("2026-03-10T16:00:00Z")) {
		t.Fatalf("resumed WarningTime = %v, want Tue 12:00 EDT (16:00Z)", st.WarningTime)
	}
	if !st.PlannedEndTime.Equal(utc("2026-03-10T17:00:00Z")) {
		t.Fatalf("resumed PlannedEndTime = %v, want Tue 13:00 EDT (17:00Z)", st.PlannedEndTime)
	}

	// Let it breach at Tue 13:00:01 EDT (17:00:01Z) without stopping.
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-10T17:00:01Z")})
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasBreached || !st.WarningReached || st.Stage != StageBreached || !st.Active {
		t.Fatalf("at breach got %+v", st)
	}
	if !st.BreachedAt.Equal(utc("2026-03-10T17:00:00Z")) {
		t.Fatalf("BreachedAt = %v, want 17:00:00Z", st.BreachedAt)
	}

	// Resolve 15 minutes later -> stays Breached, Active becomes false.
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-10T17:15:00Z"), StopMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StageBreached || st.Active || !st.HasBreached {
		t.Fatalf("stopped after breach got %+v", st)
	}
	if st.BusinessDuration != 4*3600+900 {
		t.Fatalf("BusinessDuration = %d, want 15300", st.BusinessDuration)
	}
}

func TestBreachAfterEndOfDayOutsideBusinessHours(t *testing.T) {
	t.Parallel()
	sched := weekday9to5("UTC")
	snap := Snapshot{
		Name:            "1-Day Resolution",
		TargetType:      TypeResolution,
		DurationSeconds: 8 * 3600,
		WarningPercent:  75,
		Schedule:        &sched,
	}
	// Friday 09:00 + 8h -> PlannedEndTime = Friday 17:00:00Z.
	st, err := Attach(snap, utc("2026-03-06T09:00:00Z"), false)
	if err != nil {
		t.Fatal(err)
	}
	// On Saturday noon (outside business hours), it MUST already be breached
	// because now > PlannedEndTime (Fri 17:00:00Z).
	st, err = Advance(snap, st, EvalInput{Now: utc("2026-03-07T12:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasBreached || st.Stage != StageBreached || !st.BreachedAt.Equal(utc("2026-03-06T17:00:00Z")) {
		t.Fatalf("expected breach at Fri 17:00Z on Saturday, got %+v", st)
	}
}

func TestCancelPrecedenceAndStartPaused(t *testing.T) {
	t.Parallel()
	snap := Snapshot{
		Name:            "24x7 Response",
		TargetType:      TypeResponse,
		DurationSeconds: 1800,
		WarningPercent:  50,
	}
	st, err := Attach(snap, utc("2026-03-09T10:00:00Z"), true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StagePaused || st.PlannedEndTime != nil {
		t.Fatalf("start paused got %+v", st)
	}
	// Cancel beats stop and pause.
	st, err = Advance(snap, st, EvalInput{
		Now:         utc("2026-03-09T10:10:00Z"),
		CancelMatch: true,
		StopMatch:   true,
		PauseMatch:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.Stage != StageCancelled || st.Active || st.HasBreached {
		t.Fatalf("cancelled got %+v", st)
	}
}
