package problems

import (
	"slices"
	"strings"
	"testing"
)

func TestNextStates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from string
		want []string
	}{
		{stateNew, []string{stateAssess}},
		{stateAssess, []string{stateRCA, stateResolved}},
		{stateRCA, []string{stateFix, stateResolved}},
		{stateFix, []string{stateResolved}},
		{stateResolved, []string{stateClosed, stateAssess}},
		{stateClosed, []string{stateAssess}},
		{"unknown", nil},
	}
	for _, tc := range cases {
		if got := next(tc.from); !slices.Equal(got, tc.want) {
			t.Errorf("next(%q) = %v, want %v", tc.from, got, tc.want)
		}
	}
}

func TestResolutionHelpers(t *testing.T) {
	t.Parallel()
	if !isSolved(stateResolved) || !isSolved(stateClosed) || isSolved(stateFix) || isSolved(stateNew) {
		t.Fatal("unexpected isSolved result")
	}

	pFix := &problem{number: "PRB0000007", fixNotes: "  Patched driver  ", workaround: "Reboot", resolutionCode: "fix_applied"}
	if got := incidentCloseCode(pFix); got != "solved_permanently" {
		t.Errorf("closeCode(fix) = %q, want solved_permanently", got)
	}
	if got := resolutionSummary(pFix); got != "Patched driver" {
		t.Errorf("summary(fix) = %q", got)
	}
	if note := callerResolutionNote(pFix); !strings.Contains(note, "PRB0000007") || !strings.Contains(note, "Patched driver") {
		t.Errorf("callerResolutionNote = %q", note)
	}

	pWorkaround := &problem{number: "PRB0000008", workaround: "Clear cache", resolutionCode: "risk_accepted"}
	if got := incidentCloseCode(pWorkaround); got != "solved_workaround" {
		t.Errorf("closeCode(risk_accepted) = %q, want solved_workaround", got)
	}
	if got := resolutionSummary(pWorkaround); got != "Clear cache" {
		t.Errorf("summary(workaround) = %q", got)
	}

	pOnlyWorkaround := &problem{number: "PRB0000009", workaround: "Restart service"}
	if got := incidentCloseCode(pOnlyWorkaround); got != "solved_workaround" {
		t.Errorf("closeCode(only workaround) = %q, want solved_workaround", got)
	}

	if note := workaroundNote("PRB0000010", "  Toggle feature flag  "); note != "Workaround from problem PRB0000010:\n\nToggle feature flag" {
		t.Errorf("workaroundNote = %q", note)
	}
}
