package assembly

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBuildRoutineSevenSectionsBriefInMode(t *testing.T) {
	soul := "Sos Aria. La identidad no se negocia."
	a := newTestAssembler(t, testSources(soul))
	now := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	brief := RoutineBrief{Name: "desayunos", Prompt: "recomendaciones de desayunos saludables"}

	prompt, err := a.BuildRoutine(context.Background(), now, brief)
	if err != nil {
		t.Fatalf("build routine: %v", err)
	}

	want := []string{
		`<section name="identity" trust="trusted">`,
		`<section name="profile" trust="trusted">`,
		`<section name="diary" trust="trusted">`,
		`<section name="tasks" trust="trusted">`,
		`<section name="conversation" trust="untrusted">`,
		`<section name="initiatives" trust="trusted">`,
		`<section name="mode" trust="trusted">`,
	}
	last := -1
	for _, marker := range want {
		idx := strings.Index(prompt, marker)
		if idx < 0 {
			t.Fatalf("missing section marker %q", marker)
		}
		if idx <= last {
			t.Fatalf("section %q out of order", marker)
		}
		last = idx
	}

	prefix := `<section name="identity" trust="trusted">` + "\n" + soul + "\n</section>"
	if !strings.HasPrefix(prompt, prefix) {
		t.Fatalf("identity section altered:\n%s", prompt)
	}

	modeIdx := strings.Index(prompt, `<section name="mode"`)
	if strings.LastIndex(prompt, "<section name=") != modeIdx {
		t.Fatal("mode section is not last")
	}
	for _, want := range []string{"desayunos", "desayunos saludables", "web_search", "no confiable"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("routine instruction missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "<signals>") {
		t.Fatal("routine prompt must not carry proactive signals")
	}
}

// TestBuildRoutineSharesStablePrefix pins the caching contract: only the mode
// section changes between a reactive turn and a routine, so the prompt prefix
// stays byte-identical and cacheable.
func TestBuildRoutineSharesStablePrefix(t *testing.T) {
	a := newTestAssembler(t, testSources("sos Aria"))
	now := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)

	reactive, err := a.Build(context.Background(), ModeReactive, now)
	if err != nil {
		t.Fatalf("reactive build: %v", err)
	}
	routine, err := a.BuildRoutine(context.Background(), now, RoutineBrief{Name: "desayunos", Prompt: "desayunos saludables"})
	if err != nil {
		t.Fatalf("routine build: %v", err)
	}

	marker := `<section name="mode"`
	ri := strings.LastIndex(reactive, marker)
	oi := strings.LastIndex(routine, marker)
	if ri != oi {
		t.Fatalf("mode section moved: reactive %d, routine %d", ri, oi)
	}
	if reactive[:ri] != routine[:oi] {
		t.Fatal("changing to routine altered the stable prefix")
	}
	if reactive == routine {
		t.Fatal("routine mode instruction did not change")
	}
}
