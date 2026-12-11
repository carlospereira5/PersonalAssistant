package schedule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/internal/services/journal"
	"github.com/carlospereira5/PersonalAssistant/internal/services/proactive"
	"github.com/carlospereira5/PersonalAssistant/internal/services/routines"
)

var zone = time.FixedZone("ART", -3*60*60)

type call struct {
	kind string
	at   time.Time
}

type recorder struct {
	calls []call
	err   map[string]error
}

func (r *recorder) log(kind string, at time.Time) {
	r.calls = append(r.calls, call{kind: kind, at: at})
}

func (r *recorder) kinds() []string {
	out := make([]string, 0, len(r.calls))
	for _, c := range r.calls {
		out = append(out, c.kind)
	}
	return out
}

func (r *recorder) count(kind string) int {
	n := 0
	for _, c := range r.calls {
		if c.kind == kind {
			n++
		}
	}
	return n
}

type fakeHourly struct{ rec *recorder }

func (f *fakeHourly) Run(_ context.Context, at time.Time) (proactive.Result, error) {
	f.rec.log("hourly", at)
	return proactive.Result{Reason: proactive.ReasonSent}, f.rec.err["hourly"]
}

type fakeDaily struct{ rec *recorder }

func (f *fakeDaily) Run(_ context.Context, day time.Time) (journal.DailyResult, error) {
	f.rec.log("daily", day)
	return journal.DailyResult{Reason: journal.ReasonJournaled}, f.rec.err["daily"]
}

type fakeWeekly struct{ rec *recorder }

func (f *fakeWeekly) Run(_ context.Context, week time.Time) (journal.WeeklyResult, error) {
	f.rec.log("weekly", week)
	return journal.WeeklyResult{Reason: journal.ReasonReconciled}, f.rec.err["weekly"]
}

type fakeRoutines struct{ rec *recorder }

func (f *fakeRoutines) Run(_ context.Context, at time.Time) (routines.TickResult, error) {
	f.rec.log("routines", at)
	return routines.TickResult{}, f.rec.err["routines"]
}

func (f *fakeRoutines) CatchUp(_ context.Context, now time.Time) (routines.TickResult, error) {
	f.rec.log("routines", now)
	return routines.TickResult{}, f.rec.err["routines"]
}

func newRunner(t *testing.T, now time.Time) (*Runner, *recorder) {
	t.Helper()
	rec := &recorder{err: map[string]error{}}
	runner, err := New(Config{
		Hourly:   &fakeHourly{rec: rec},
		Daily:    &fakeDaily{rec: rec},
		Weekly:   &fakeWeekly{rec: rec},
		Routines: &fakeRoutines{rec: rec},
		Location: zone,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return runner, rec
}

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 3, day, hour, minute, 0, 0, zone)
}

// 2026-03-10 is a Tuesday, 2026-03-09 a Monday, 2026-03-15 a Sunday.

func TestTickMidDayRunsHourlyAndRoutines(t *testing.T) {
	runner, rec := newRunner(t, at(10, 15, 0))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	want := []string{"hourly", "routines"}
	got := rec.kinds()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if !rec.calls[0].at.Equal(at(10, 15, 0)) {
		t.Fatalf("hourly at = %s", rec.calls[0].at)
	}
}

func TestTickAtDailyCloseAlsoClosesTheDay(t *testing.T) {
	runner, rec := newRunner(t, at(10, 23, 59))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	want := []string{"hourly", "routines", "daily"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	if got[2] != "daily" {
		t.Fatalf("calls = %v", got)
	}
	if !rec.calls[2].at.Equal(at(10, 23, 59)) {
		t.Fatalf("daily closed %s", rec.calls[2].at)
	}
}

func TestTickOneMinuteEarlyDoesNotCloseTheDay(t *testing.T) {
	runner, rec := newRunner(t, at(10, 23, 58))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := rec.kinds(); len(got) != 2 || got[0] != "hourly" || got[1] != "routines" {
		t.Fatalf("calls = %v", got)
	}
}

func TestTickOnSundayNightReconcilesTheWeek(t *testing.T) {
	runner, rec := newRunner(t, at(15, 23, 59))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	want := []string{"hourly", "routines", "daily", "weekly"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls = %v, want %v", got, want)
		}
	}
}

func TestCatchUpClosesYesterdayAndRunsOneHourlyEvaluation(t *testing.T) {
	runner, rec := newRunner(t, at(10, 13, 20))

	result, err := runner.CatchUp(context.Background())
	if err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	if result.Daily.Reason != journal.ReasonJournaled {
		t.Fatalf("daily = %+v", result.Daily)
	}

	want := []string{"hourly", "routines", "daily"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	if !rec.calls[2].at.Equal(at(9, 13, 20)) {
		t.Fatalf("yesterday closed at %s", rec.calls[2].at)
	}

	// Exactly one hourly evaluation for the current window, no replay of
	// the missed hours (10:00 was fine, 11:00 and 12:00 were down). Routines
	// catch up at most once per routine, not once per missed minute.
	if n := rec.count("hourly"); n != 1 {
		t.Fatalf("hourly evaluations = %d", n)
	}
	if n := rec.count("routines"); n != 1 {
		t.Fatalf("routines catch-up runs = %d", n)
	}
}

func TestCatchUpOnMondayReconcilesLastWeek(t *testing.T) {
	runner, rec := newRunner(t, at(9, 8, 30))

	result, err := runner.CatchUp(context.Background())
	if err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	if result.Weekly == nil {
		t.Fatal("expected a weekly catch-up on Monday")
	}
	want := []string{"hourly", "routines", "daily", "weekly"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	if !rec.calls[3].at.Equal(at(8, 8, 30)) {
		t.Fatalf("weekly ran for %s", rec.calls[3].at)
	}
}

func TestCatchUpOnTuesdaySkipsTheWeekly(t *testing.T) {
	runner, rec := newRunner(t, at(10, 8, 30))

	if _, err := runner.CatchUp(context.Background()); err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	for _, c := range rec.calls {
		if c.kind == "weekly" {
			t.Fatalf("weekly must not run on a Tuesday: %v", rec.calls)
		}
	}
}

func TestCatchUpKeepsGoingWhenOneTickFails(t *testing.T) {
	runner, rec := newRunner(t, at(10, 13, 20))
	rec.err["hourly"] = errors.New("provider down")

	result, err := runner.CatchUp(context.Background())
	if err == nil {
		t.Fatal("expected the hourly error to surface")
	}
	if result.Daily.Reason != journal.ReasonJournaled {
		t.Fatalf("daily must still run: %+v", result.Daily)
	}
	if got := rec.kinds(); len(got) != 3 {
		t.Fatalf("calls = %v", got)
	}
}

func TestTickJoinsErrors(t *testing.T) {
	runner, rec := newRunner(t, at(15, 23, 59))
	rec.err["daily"] = errors.New("db locked")
	rec.err["weekly"] = errors.New("no profile")

	err := runner.Tick(context.Background())
	if err == nil {
		t.Fatal("expected errors")
	}
	if !errors.Is(err, rec.err["daily"]) || !errors.Is(err, rec.err["weekly"]) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewRequiresDependencies(t *testing.T) {
	rec := &recorder{err: map[string]error{}}
	base := Config{
		Hourly:   &fakeHourly{rec: rec},
		Daily:    &fakeDaily{rec: rec},
		Weekly:   &fakeWeekly{rec: rec},
		Routines: &fakeRoutines{rec: rec},
		Location: zone,
	}

	cases := map[string]func(*Config){
		"hourly":   func(c *Config) { c.Hourly = nil },
		"daily":    func(c *Config) { c.Daily = nil },
		"weekly":   func(c *Config) { c.Weekly = nil },
		"routines": func(c *Config) { c.Routines = nil },
		"location": func(c *Config) { c.Location = nil },
	}
	for name, mutate := range cases {
		cfg := base
		mutate(&cfg)
		if _, err := New(cfg); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestTickAfterMidnightClosesThePreviousDay(t *testing.T) {
	runner, rec := newRunner(t, at(11, 0, 3))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	want := []string{"hourly", "routines", "daily"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	if !rec.calls[2].at.Equal(at(10, 0, 3)) {
		t.Fatalf("closed %s, want the previous day", rec.calls[2].at)
	}
}

func TestTickAfterGraceDoesNotCloseTheDay(t *testing.T) {
	runner, rec := newRunner(t, at(11, 0, 6))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := rec.kinds(); len(got) != 2 {
		t.Fatalf("calls = %v", got)
	}
}

func TestTickMondayAfterMidnightReconcilesLastWeek(t *testing.T) {
	runner, rec := newRunner(t, at(16, 0, 2))

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	want := []string{"hourly", "routines", "daily", "weekly"}
	got := rec.kinds()
	if len(got) != len(want) {
		t.Fatalf("calls = %v", got)
	}
	if !rec.calls[3].at.Equal(at(15, 0, 2)) {
		t.Fatalf("weekly ran for %s", rec.calls[3].at)
	}
}
