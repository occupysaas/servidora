package flows

import (
	"slices"
	"testing"
)

func TestCountStepsAndFindStepName(t *testing.T) {
	t.Parallel()
	tree := []Step{
		{ID: "s1", Name: "Update", Kind: StepUpdateRecord},
		{
			ID: "s2", Name: "Branch", Kind: StepCondition,
			ThenSteps: []Step{
				{ID: "s3", Name: "Nested Then", Kind: StepCreateTask},
			},
			ElseSteps: []Step{
				{
					ID: "s4", Name: "Inner Branch", Kind: StepCondition,
					ThenSteps: []Step{{ID: "s5", Name: "Deep Step", Kind: StepWait}},
				},
			},
		},
	}
	if got := countSteps(tree); got != 5 {
		t.Fatalf("countSteps = %d, want 5", got)
	}
	if got := findStepName(tree, "s5"); got != "Deep Step" {
		t.Fatalf("findStepName(s5) = %q, want Deep Step", got)
	}
	if got := findStepName(tree, "missing"); got != "missing" {
		t.Fatalf("findStepName(missing) = %q, want missing", got)
	}
}

func TestResolveList(t *testing.T) {
	t.Parallel()
	root := []Step{
		{
			ID: "c1", Name: "Check", Kind: StepCondition,
			ThenSteps: []Step{{ID: "t1", Name: "Then Task", Kind: StepCreateTask}},
			ElseSteps: []Step{{ID: "e1", Name: "Else Wait", Kind: StepWait}},
		},
	}
	got, err := resolveList(root, nil)
	if err != nil || len(got) != 1 || got[0].ID != "c1" {
		t.Fatalf("root resolveList = %v, %v", got, err)
	}
	thenList, err := resolveList(root, []stepRef{{Index: 0, Branch: "then"}})
	if err != nil || len(thenList) != 1 || thenList[0].ID != "t1" {
		t.Fatalf("then resolveList = %v, %v", thenList, err)
	}
	elseList, err := resolveList(root, []stepRef{{Index: 0, Branch: "else"}})
	if err != nil || len(elseList) != 1 || elseList[0].ID != "e1" {
		t.Fatalf("else resolveList = %v, %v", elseList, err)
	}
	if _, err := resolveList(root, []stepRef{{Index: 5, Branch: "then"}}); err == nil {
		t.Fatal("expected out-of-bounds error")
	}
	if _, err := resolveList(root, []stepRef{{Index: 0, Branch: "bogus"}}); err == nil {
		t.Fatal("expected invalid branch error")
	}
}

func TestTemplateExtractionAndInterpolation(t *testing.T) {
	t.Parallel()
	fields := extractTemplateFields("Follow up {{number}}: {{short_description}}", "Owner {{assigned_to.name}} ({{number}})")
	want := []string{"number", "short_description", "assigned_to.name"}
	if !slices.Equal(fields, want) {
		t.Fatalf("extractTemplateFields = %v, want %v", fields, want)
	}
	rendered := interpolateTemplate("Follow up {{number}}: {{short_description}} [{{missing}}]", map[string]string{
		"number":            "INC0000001",
		"short_description": "Router down",
	})
	if rendered != "Follow up INC0000001: Router down []" {
		t.Fatalf("interpolateTemplate = %q", rendered)
	}
	// Arbitrary expressions are NOT evaluated (no scripting).
	safe := interpolateTemplate("Keep {{1+1}} and {{javascript:alert(1)}} literal", map[string]string{})
	if safe != "Keep {{1+1}} and {{javascript:alert(1)}} literal" {
		t.Fatalf("non-field tokens should stay literal, got %q", safe)
	}
}
