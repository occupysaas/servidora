package sla

import (
	"fmt"
	"math"
	"time"
)

// Target types.
const (
	TypeResponse   = "response"
	TypeResolution = "resolution"
)

// Stages of a task_sla record.
const (
	StageInProgress = "in_progress"
	StagePaused     = "paused"
	StageAchieved   = "achieved"
	StageBreached   = "breached"
	StageCancelled  = "cancelled"
)

// Snapshot is the immutable copy of a target definition and its schedule saved
// on each task_sla when it attaches. Later edits to the definition or schedule
// do not alter running targets.
type Snapshot struct {
	Name            string    `json:"name"`
	TargetType      string    `json:"targetType"`
	DurationSeconds int64     `json:"durationSeconds"`
	WarningPercent  int       `json:"warningPercent"`
	PauseCondition  string    `json:"pauseCondition,omitempty"`
	StopCondition   string    `json:"stopCondition,omitempty"`
	CancelCondition string    `json:"cancelCondition,omitempty"`
	Schedule        *Schedule `json:"schedule,omitempty"`
}

// State is the persisted runtime state of one task_sla record.
type State struct {
	Stage               string
	Active              bool
	HasBreached         bool
	WarningReached      bool
	StartTime           time.Time
	SegmentStart        time.Time
	PlannedEndTime      *time.Time
	WarningTime         *time.Time
	PauseTime           *time.Time
	EndTime             *time.Time
	BreachedAt          *time.Time
	AccumulatedBizSec   int64
	AccumulatedPauseSec int64
	AccumulatedBizPause int64
	BusinessDuration    int64
	BusinessPauseDur    int64
	Duration            int64
	PauseDuration       int64
	BusinessPercentage  float64
}

// EvalInput supplies the deterministic clock instant and current task condition
// matches when advancing a target's state.
type EvalInput struct {
	Now         time.Time
	CancelMatch bool
	StopMatch   bool
	PauseMatch  bool
}

// LiveStatus is the read-time projected status of a task_sla at a given instant.
type LiveStatus struct {
	Stage                    string     `json:"stage"`
	Active                   bool       `json:"active"`
	HasBreached              bool       `json:"hasBreached"`
	WarningReached           bool       `json:"warningReached"`
	StartTime                time.Time  `json:"startTime"`
	PlannedEndTime           *time.Time `json:"plannedEndTime,omitempty"`
	WarningTime              *time.Time `json:"warningTime,omitempty"`
	PauseTime                *time.Time `json:"pauseTime,omitempty"`
	EndTime                  *time.Time `json:"endTime,omitempty"`
	BreachedAt               *time.Time `json:"breachedAt,omitempty"`
	BusinessDurationSeconds  int64      `json:"businessDurationSeconds"`
	BusinessPauseSeconds     int64      `json:"businessPauseSeconds"`
	DurationSeconds          int64      `json:"durationSeconds"`
	PauseDurationSeconds     int64      `json:"pauseDurationSeconds"`
	RemainingBusinessSeconds int64      `json:"remainingBusinessSeconds"`
	BusinessPercentage       float64    `json:"businessPercentage"`
}

func warningDuration(durationSec int64, warningPercent int) time.Duration {
	if warningPercent <= 0 || durationSec <= 0 {
		return 0
	}
	// Exact integer seconds (floor) when warning threshold is reached.
	sec := (durationSec * int64(warningPercent)) / 100
	if sec < 1 {
		sec = 1
	}
	return time.Duration(sec) * time.Second
}

func calcPercentage(elapsedSec, targetSec int64) float64 {
	if targetSec <= 0 || elapsedSec <= 0 {
		return 0
	}
	pct := (float64(elapsedSec) * 100.0) / float64(targetSec)
	return math.Round(pct*100) / 100
}

func ptrTime(t time.Time) *time.Time {
	u := t.UTC().Truncate(time.Second)
	return &u
}

func optUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return ptrTime(*t)
}

// Attach initializes a brand-new task_sla State at now for the given Snapshot.
// Callers must verify start_condition matched and neither stop nor cancel matched.
func Attach(snap Snapshot, now time.Time, paused bool) (State, error) {
	now = now.UTC().Truncate(time.Second)
	sched, err := Compile(snap.Schedule)
	if err != nil {
		return State{}, fmt.Errorf("compile snapshot schedule: %w", err)
	}
	st := State{
		Active:       true,
		StartTime:    now,
		SegmentStart: now,
	}
	if paused {
		st.Stage = StagePaused
		st.PauseTime = ptrTime(now)
		return st, nil
	}
	st.Stage = StageInProgress
	targetDur := time.Duration(snap.DurationSeconds) * time.Second
	st.PlannedEndTime = ptrTime(sched.Add(now, targetDur))
	if snap.WarningPercent > 0 {
		warnDur := warningDuration(snap.DurationSeconds, snap.WarningPercent)
		st.WarningTime = ptrTime(sched.Add(now, warnDur))
	}
	return st, nil
}

// Advance computes the next persisted State from cur given clock time and
// condition matches. Already-inactive targets are returned unchanged.
func Advance(snap Snapshot, cur State, in EvalInput) (State, error) {
	if !cur.Active {
		return cur, nil
	}
	now := in.Now.UTC().Truncate(time.Second)
	if now.Before(cur.SegmentStart) {
		now = cur.SegmentStart
	}
	sched, err := Compile(snap.Schedule)
	if err != nil {
		return State{}, fmt.Errorf("compile snapshot schedule: %w", err)
	}
	next := cur

	wasPaused := cur.Stage == StagePaused
	var totalBiz, totalWallPause, totalBizPause int64
	if wasPaused {
		deltaWall := max(int64(0), int64(now.Sub(cur.SegmentStart)/time.Second))
		deltaBiz := int64(sched.Elapsed(cur.SegmentStart, now) / time.Second)
		totalBiz = cur.AccumulatedBizSec
		totalWallPause = cur.AccumulatedPauseSec + deltaWall
		totalBizPause = cur.AccumulatedBizPause + deltaBiz
	} else {
		deltaBiz := int64(sched.Elapsed(cur.SegmentStart, now) / time.Second)
		totalBiz = cur.AccumulatedBizSec + deltaBiz
		totalWallPause = cur.AccumulatedPauseSec
		totalBizPause = cur.AccumulatedBizPause

		// Detect warning/breach crossed during the running segment before
		// applying any state transition at `now`.
		if !next.WarningReached && snap.WarningPercent > 0 && next.WarningTime != nil && !now.Before(*next.WarningTime) {
			next.WarningReached = true
		}
		if !next.HasBreached && next.PlannedEndTime != nil && now.After(*next.PlannedEndTime) {
			next.HasBreached = true
			next.BreachedAt = ptrTime(*next.PlannedEndTime)
			if snap.WarningPercent > 0 {
				next.WarningReached = true
			}
		}
	}

	totalWall := max(int64(0), int64(now.Sub(cur.StartTime)/time.Second))
	next.BusinessDuration = totalBiz
	next.BusinessPauseDur = totalBizPause
	next.Duration = totalWall
	next.PauseDuration = totalWallPause
	next.BusinessPercentage = calcPercentage(totalBiz, snap.DurationSeconds)

	// Precedence: cancel > stop > pause > running.
	switch {
	case in.CancelMatch:
		next.Active = false
		next.Stage = StageCancelled
		next.EndTime = ptrTime(now)
		next.PauseTime = nil
		next.AccumulatedBizSec = totalBiz
		next.AccumulatedPauseSec = totalWallPause
		next.AccumulatedBizPause = totalBizPause
		next.SegmentStart = now

	case in.StopMatch:
		next.Active = false
		next.EndTime = ptrTime(now)
		next.PauseTime = nil
		next.AccumulatedBizSec = totalBiz
		next.AccumulatedPauseSec = totalWallPause
		next.AccumulatedBizPause = totalBizPause
		next.SegmentStart = now
		if next.HasBreached {
			next.Stage = StageBreached
		} else {
			next.Stage = StageAchieved
		}

	case in.PauseMatch:
		if !wasPaused {
			next.AccumulatedBizSec = totalBiz
			next.SegmentStart = now
			next.PauseTime = ptrTime(now)
			next.PlannedEndTime = nil
			if !next.WarningReached {
				next.WarningTime = nil
			}
		}
		next.Stage = StagePaused
		next.Active = true

	default:
		// Running (either continuing or resuming from pause).
		if wasPaused {
			next.AccumulatedPauseSec = totalWallPause
			next.AccumulatedBizPause = totalBizPause
			next.SegmentStart = now
			next.PauseTime = nil
			if next.HasBreached {
				if next.BreachedAt != nil {
					next.PlannedEndTime = ptrTime(*next.BreachedAt)
				} else {
					next.PlannedEndTime = ptrTime(now)
				}
			} else {
				remSec := snap.DurationSeconds - next.AccumulatedBizSec
				if remSec <= 0 {
					next.PlannedEndTime = ptrTime(now)
				} else {
					next.PlannedEndTime = ptrTime(sched.Add(now, time.Duration(remSec)*time.Second))
				}
			}
			if snap.WarningPercent > 0 && !next.WarningReached {
				warnDur := warningDuration(snap.DurationSeconds, snap.WarningPercent)
				remWarn := warnDur - time.Duration(next.AccumulatedBizSec)*time.Second
				if remWarn <= 0 {
					next.WarningReached = true
					next.WarningTime = ptrTime(now)
				} else {
					next.WarningTime = ptrTime(sched.Add(now, remWarn))
				}
			}
		}
		next.Active = true
		if next.HasBreached {
			next.Stage = StageBreached
		} else {
			next.Stage = StageInProgress
		}
	}

	return next, nil
}

// Project computes the live, read-time status of a target at clock instant now
// without mutating persisted state.
func Project(snap Snapshot, cur State, now time.Time) (LiveStatus, error) {
	st := cur
	if cur.Active {
		var err error
		st, err = Advance(snap, cur, EvalInput{
			Now:        now,
			PauseMatch: cur.Stage == StagePaused,
		})
		if err != nil {
			return LiveStatus{}, err
		}
	}
	rem := snap.DurationSeconds - st.BusinessDuration
	if rem < 0 {
		rem = 0
	}
	return LiveStatus{
		Stage:                    st.Stage,
		Active:                   st.Active,
		HasBreached:              st.HasBreached,
		WarningReached:           st.WarningReached,
		StartTime:                st.StartTime.UTC().Truncate(time.Second),
		PlannedEndTime:           optUTC(st.PlannedEndTime),
		WarningTime:              optUTC(st.WarningTime),
		PauseTime:                optUTC(st.PauseTime),
		EndTime:                  optUTC(st.EndTime),
		BreachedAt:               optUTC(st.BreachedAt),
		BusinessDurationSeconds:  st.BusinessDuration,
		BusinessPauseSeconds:     st.BusinessPauseDur,
		DurationSeconds:          st.Duration,
		PauseDurationSeconds:     st.PauseDuration,
		RemainingBusinessSeconds: rem,
		BusinessPercentage:       st.BusinessPercentage,
	}, nil
}
