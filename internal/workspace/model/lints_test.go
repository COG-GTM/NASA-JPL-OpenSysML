package model

import (
	"testing"

	"github.com/Open-MBEE/OpenSysML/internal/check/passes"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/diag"
)

const lintModel = `package P {
	state def Machine {
		entry; then idle;
		state idle; state busy;
		transition first idle when Strat then busy;
	}
}`

func lintCount(diags []diag.Diagnostic, code string) int {
	n := 0
	for _, d := range diags {
		if d.Code == code {
			n++
		}
	}
	return n
}

func TestWorkspaceDisablesALint(t *testing.T) {
	ws := NewWorkspace()
	ws.Open("a.sysml", []byte(lintModel), 1)
	if lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal) != 1 {
		t.Fatalf("want the lint on by default: %v", ws.Diagnostics("a.sysml"))
	}
	if err := ws.SetDisabledLints([]string{passes.CodeUndeclaredSignal}); err != nil {
		t.Fatal(err)
	}
	if n := lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal); n != 0 {
		t.Fatalf("Diagnostics kept %d disabled finding(s)", n)
	}
	if _, diags, _ := ws.AnalyzedContent("a.sysml"); lintCount(diags, passes.CodeUndeclaredSignal) != 0 {
		t.Fatal("AnalyzedContent kept a disabled finding")
	}
	if all := ws.DiagnosticsAll([]string{"a.sysml"}); lintCount(all[0], passes.CodeUndeclaredSignal) != 0 {
		t.Fatal("DiagnosticsAll kept a disabled finding")
	}
	if got := ws.DisabledLints(); len(got) != 1 || got[0] != passes.CodeUndeclaredSignal {
		t.Fatalf("DisabledLints = %v", got)
	}
	if err := ws.SetDisabledLints(nil); err != nil {
		t.Fatal(err)
	}
	if lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal) != 1 {
		t.Fatal("re-enabling the lint did not bring its finding back")
	}
}

func TestWorkspaceRejectsAnUnknownLint(t *testing.T) {
	ws := NewWorkspace(WithDisabledLints(passes.CodePortTypeMismatch))
	if err := ws.SetDisabledLints([]string{"no-such-lint"}); err == nil {
		t.Fatal("an unknown code was accepted")
	}
	if got := ws.DisabledLints(); len(got) != 1 || got[0] != passes.CodePortTypeMismatch {
		t.Fatalf("a rejected setting changed the lints: %v", got)
	}
}

// An opt-in lint is left out until enabled, on every read of the diagnostics,
// and a disabled lint stays out even when enabled.
func TestWorkspaceEnablesAnOptInLint(t *testing.T) {
	const src = `package P { private import ScalarValues::*; attribute x : Real = 0.1; }`
	ws := NewWorkspace()
	ws.Open("a.sysml", []byte(src), 1)
	if n := lintCount(ws.Diagnostics("a.sysml"), passes.CodeRoundedRealLiteral); n != 0 {
		t.Fatalf("want the opt-in lint off by default, got %d finding(s)", n)
	}
	if err := ws.SetEnabledLints([]string{passes.CodeRoundedRealLiteral}); err != nil {
		t.Fatal(err)
	}
	if lintCount(ws.Diagnostics("a.sysml"), passes.CodeRoundedRealLiteral) != 1 {
		t.Fatalf("Diagnostics left out an enabled lint: %v", ws.Diagnostics("a.sysml"))
	}
	if _, diags, _ := ws.AnalyzedContent("a.sysml"); lintCount(diags, passes.CodeRoundedRealLiteral) != 1 {
		t.Fatal("AnalyzedContent left out an enabled lint")
	}
	if all := ws.DiagnosticsAll([]string{"a.sysml"}); lintCount(all[0], passes.CodeRoundedRealLiteral) != 1 {
		t.Fatal("DiagnosticsAll left out an enabled lint")
	}
	if got := ws.EnabledLints(); len(got) != 1 || got[0] != passes.CodeRoundedRealLiteral {
		t.Fatalf("EnabledLints = %v", got)
	}
	if err := ws.SetDisabledLints([]string{passes.CodeRoundedRealLiteral}); err != nil {
		t.Fatal(err)
	}
	if n := lintCount(ws.Diagnostics("a.sysml"), passes.CodeRoundedRealLiteral); n != 0 {
		t.Fatalf("a disabled lint reported %d finding(s) though enabled", n)
	}
	if err := ws.SetEnabledLints([]string{"no-such-lint"}); err == nil {
		t.Fatal("an unknown code was accepted")
	}
	if got := ws.EnabledLints(); len(got) != 1 {
		t.Fatalf("a rejected setting changed the enabled lints: %v", got)
	}
	if got := NewWorkspace(WithEnabledLints(passes.CodeRoundedRealLiteral)).EnabledLints(); len(got) != 1 {
		t.Fatalf("WithEnabledLints = %v", got)
	}
}

// A signal another open document sends silences the lint, and closing that
// document brings it back: the sent names are a workspace-wide union.
func TestWorkspaceSignalLintFollowsOtherDocuments(t *testing.T) {
	ws := NewWorkspace()
	ws.Open("a.sysml", []byte(lintModel), 1)
	if lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal) != 1 {
		t.Fatal("want the lint before anything sends Strat")
	}
	ws.Open("b.sysml", []byte(`package S { attribute def Strat; part def Sender { action a { send Strat to self; } } }`), 1)
	if n := lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal); n != 0 {
		t.Fatalf("a sent signal kept %d finding(s)", n)
	}
	ws.Close("b.sysml")
	if lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal) != 1 {
		t.Fatal("closing the sender did not bring the finding back")
	}
}

// A sender held as its interface record still silences the lint: the record
// keeps the names its body sends.
func TestWorkspaceSignalLintReadsRecordedSenders(t *testing.T) {
	// Keep the set of consumed names stable when the machine opens, so the
	// sender's own unconsumed-signal finding does not need refreshing.
	sender := []byte(`package S { attribute def Strat; part def Sender {
		action a { send Strat to self; }
		action receive { accept Strat; }
	} }`)
	loaded := NewWorkspace()
	loaded.OpenAll([]Input{{Name: "b.sysml", Content: sender, Version: 1}})
	loaded.DiagnosticsAll([]string{"b.sysml"})
	rec, err := loaded.InterfaceRecord("b.sysml")
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.Scope.Gathered.SentSignals; len(got) != 1 || got[0] != "Strat" {
		t.Fatalf("the record keeps sent signals %v, want [Strat]", got)
	}

	ws := NewWorkspace()
	if err := ws.OpenRecorded(rec, sender); err != nil {
		t.Fatal(err)
	}
	ws.Open("a.sysml", []byte(lintModel), 1)
	if n := lintCount(ws.Diagnostics("a.sysml"), passes.CodeUndeclaredSignal); n != 0 {
		t.Fatalf("a recorded sender's signal kept %d finding(s)", n)
	}
	if !ws.Recorded("b.sysml") {
		t.Fatal("b.sysml was hydrated: the fixture does not exercise a recorded sender")
	}
}

func TestUnconsumedSignalFollowsConsumers(t *testing.T) {
	const code = passes.CodeUnconsumedSignal
	const sender = "package S { attribute def Strat; action emit { send Strat to self; } }"
	ws := NewWorkspace(WithEnabledLints(code))
	ws.Open("s.sysml", []byte(sender), 1)
	check := func(want int) {
		t.Helper()
		if got := lintCount(ws.Diagnostics("s.sysml"), code); got != want {
			t.Fatalf("got %d unconsumed signals, want %d", got, want)
		}
	}
	check(1)
	ws.Open("m.sysml", []byte(lintModel), 1)
	check(0)
	ws.Close("m.sysml")
	check(1)

	loaded := NewWorkspace()
	loaded.Open("s.sysml", []byte(sender), 1)
	loaded.Open("m.sysml", []byte(lintModel), 1)
	loaded.Diagnostics("m.sysml")
	rec, err := loaded.InterfaceRecord("m.sysml")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.OpenRecorded(rec, []byte(lintModel)); err != nil {
		t.Fatal(err)
	}
	check(0)
	if !ws.Recorded("m.sysml") {
		t.Fatal("expected a recorded consumer")
	}
}

func TestUnconsumedSignalRecordedSenderFollowsAlias(t *testing.T) {
	// The type error skips the identity pass, whose workspace-wide reads
	// would otherwise mask a missing dependency on the consumed name.
	sender := []byte(`package S {
		attribute broken : ScalarValues::Integer = true;
		action emit { send new D::Ping() to self; }
	}`)
	alias := []byte("package A { alias Event for D::Ping; }")
	receiver := []byte("package R { action receive { accept msg : A::Event; } }")
	ws := NewWorkspace(WithEnabledLints(passes.CodeUnconsumedSignal))
	ws.Open("defs.sysml", []byte("package D { item def Ping; item def Pong; }"), 1)
	ws.Open("sender.sysml", sender, 1)
	ws.Open("alias.sysml", alias, 1)
	ws.Open("receiver.sysml", receiver, 1)
	check := func(want int) {
		t.Helper()
		if got := lintCount(ws.Diagnostics("sender.sysml"), passes.CodeUnconsumedSignal); got != want {
			t.Fatalf("got %d unconsumed signals, want %d", got, want)
		}
	}
	check(0)
	rec, err := ws.InterfaceRecord("sender.sysml")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.OpenRecorded(rec, sender); err != nil {
		t.Fatal(err)
	}
	check(0)
	if !ws.Recorded("sender.sysml") {
		t.Fatal("expected a recorded sender before retargeting the alias")
	}
	ws.Open("alias.sysml", []byte("package A { alias Event for D::Pong; }"), 2)
	check(1)
	ws.Open("alias.sysml", alias, 3)
	check(0)
}

func TestUnconsumedSignalRefreshesRecordedSender(t *testing.T) {
	sender := []byte("package S { attribute def Strat; action emit { send Strat to self; } }")
	loaded := NewWorkspace()
	loaded.Open("s.sysml", sender, 1)
	rec, err := loaded.InterfaceRecord("s.sysml")
	if err != nil {
		t.Fatal(err)
	}
	ws := NewWorkspace(WithEnabledLints(passes.CodeUnconsumedSignal))
	if err := ws.OpenRecorded(rec, sender); err != nil {
		t.Fatal(err)
	}
	if lintCount(ws.Diagnostics("s.sysml"), passes.CodeUnconsumedSignal) != 1 {
		t.Fatal("expected a warning for the recorded sender")
	}
	ws.Open("m.sysml", []byte(lintModel), 1)
	if lintCount(ws.Diagnostics("s.sysml"), passes.CodeUnconsumedSignal) != 0 {
		t.Fatal("opening the first consumer left a stale warning on the sender")
	}
}

const portLintDefs = `package D {
	item def Power; item def Fuel;
	port def PowerOut { out item p : Power; }
	port def FuelIn { in item f : Fuel; }
	part def Source { port power : PowerOut; }
	part def Sink { port fuel : FuelIn; }
	part def Return { port back : ~PowerOut; }
	part def Frame { port src : PowerOut; }
	interface def Mount { end a : PowerOut; end b : ~PowerOut; }
}`

// portLintCount is the port-type-mismatch findings on a user of portLintDefs,
// the definitions held parsed, or as their interface record when recorded.
func portLintCount(t *testing.T, user string, recorded bool) int {
	t.Helper()
	defs := []byte(portLintDefs)
	ws := NewWorkspace()
	if recorded {
		loaded := NewWorkspace()
		loaded.OpenAll([]Input{{Name: "d.sysml", Content: defs, Version: 1}})
		loaded.DiagnosticsAll([]string{"d.sysml"})
		rec, err := loaded.InterfaceRecord("d.sysml")
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.OpenRecorded(rec, defs); err != nil {
			t.Fatal(err)
		}
	} else {
		ws.Open("d.sysml", defs, 1)
	}
	ws.Open("u.sysml", []byte(user), 1)
	n := lintCount(ws.Diagnostics("u.sysml"), passes.CodePortTypeMismatch)
	if recorded && !ws.Recorded("d.sysml") {
		t.Fatal("d.sysml was hydrated: the fixture does not exercise recorded definitions")
	}
	return n
}

// The port lint judges a connection the same whether the definitions it
// reaches are parsed or held as their interface record.
func TestWorkspacePortLintReadsRecordedDefinitions(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"unrelated ports", `connect s.power to k.fuel;`, 1},
		{"typed by an interface with port ends", `interface : Mount connect s.power to k.fuel;`, 0},
		{"a conjugated port", `part r : Return; connect s.power to r.back;`, 0},
		{"a redefinition inheriting an unrelated type", `part d : Frame { port :>> src; port q : FuelIn; connect src to q; }`, 1},
		{"a redefinition inheriting a conjugate type", `part d : Frame { port :>> src; port q : ~PowerOut; connect src to q; }`, 0},
	}
	for _, tc := range cases {
		user := "package U { private import D::*; part sys { part s : Source; part k : Sink; " + tc.body + " } }"
		for _, recorded := range []bool{false, true} {
			if n := portLintCount(t, user, recorded); n != tc.want {
				t.Errorf("%s (recorded %v): %d finding(s), want %d", tc.name, recorded, n, tc.want)
			}
		}
	}
}
