package passes

import (
	"strings"
	"testing"

	"github.com/Open-MBEE/OpenSysML/internal/semantic/symbols"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/diag"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/parser"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/source"
)

func TestUnconsumedSignalLintConsumers(t *testing.T) {
	for _, consumer := range []string{
		"state def M { state a; state b; transition first a when Ping then b; }",
		"state def M { state a; state b; transition first a accept Ping then b; }",
		"state def M { state a; state b; transition first a accept msg : Ping via p then b; }",
		"action receive { accept Ping; }",
		"action receive { action waitForPing accept msg : Ping; }",
		"action receive { accept P::Ping via p; }",
		"alias Request for Ping; action receive { accept Request; }",
	} {
		t.Run(consumer, func(t *testing.T) {
			src := `package P { attribute def Ping; part def Sender {
				port p; attribute request : Ping;
				action emit { send new Ping() via p; send request to self; }
				` + consumer + `
			} }`
			wantLints(t, src, CodeUnconsumedSignal)
		})
	}
}

func TestUnconsumedSignalLintEventReferences(t *testing.T) {
	const src = `package P {
		item def Ping;
		part def Unit { item alert : Ping; }
		action controller {
			item shutDown : Ping;
			part left : Unit; part right : Unit;
			action emit {
				send shutDown to stop;
				send right.alert to interrupt;
				send left.alert to interrupt;
				send new Ping() to interrupt;
			}
			action stop accept :> shutDown;
			action interrupt accept :> right.alert;
		}
	}`
	wantLints(t, src, CodeUnconsumedSignal, []string{"Ping"}, []string{"Ping"})
	got := lintDiags(t, src, CodeUnconsumedSignal, diag.ConformanceDefault)
	if got[0].Span.Offset != strings.Index(src, "send left") || got[1].Span.Offset != strings.Index(src, "send new") {
		t.Fatalf("only left.alert and new Ping() lack a consumer, got %+v", got)
	}
}

func TestUnconsumedSignalLintInvokedEvents(t *testing.T) {
	const src = `package P {
		attribute def Reading;
		calc def sample { return r : Reading; }
		part def Sender {
			action alert;
			action emit { send alert() to self; send sample() to self; }
			action receive accept :> alert;
		}
		part def Other {
			action sample;
			action receive accept :> sample;
		}
	}`
	wantLints(t, src, CodeUnconsumedSignal, []string{"Reading"})
	wantLints(t, strings.Replace(src, "action receive accept :> alert;", "", 1),
		CodeUnconsumedSignal, []string{"alert"}, []string{"Reading"})
}

func TestUnconsumedSignalLintEventDoesNotConsumeDefinition(t *testing.T) {
	const src = `package P {
		action def Ping;
		part def Sender {
			action emit { send Ping() to self; send new Ping() to self; }
		}
		part def Other {
			action Ping;
			action wait accept :> Ping;
		}
	}`
	wantLints(t, src, CodeUnconsumedSignal, []string{"Ping"}, []string{"Ping"})
	wantLints(t, strings.Replace(src, "accept :> Ping", "accept P::Ping", 1), CodeUnconsumedSignal)
}

func TestUnconsumedSignalLintEachSend(t *testing.T) {
	const src = `package P {
		attribute def Ping; attribute def Pnig;
		part def Sender {
			action emit { send new Pnig() to self; send Pnig to self; send Ping to self; }
			action receive { accept msg : Ping; }
		}
	}`
	want := []string{"Pnig", "did you mean Ping?"}
	wantLints(t, src, CodeUnconsumedSignal, want, want)
	got := lintDiags(t, src, CodeUnconsumedSignal, diag.ConformanceDefault)
	if got[0].Span.Offset != strings.Index(src, "send new") || got[1].Span.Offset != strings.Index(src, "send Pnig") {
		t.Fatalf("want one warning at each unmatched send, got %+v", got)
	}
}

func TestUnconsumedSignalLintScalarAlternatives(t *testing.T) {
	const src = `package P { part def Sender {
		action emit { send 2.5 to self; }
		state def M { state a; state b; transition first a when Rael then b; }
	} }`
	wantLints(t, src, CodeUnconsumedSignal, []string{"Real", "did you mean Rael?"})
	wantLints(t, strings.ReplaceAll(src, "Rael", "Real"), CodeUnconsumedSignal)
}

func TestUnconsumedSignalLintExternal(t *testing.T) {
	const src = `package P {
		attribute def ExternalEvent;
		action emit { send { in :>> payload : ExternalEvent; } }
	}`
	got := lintDiags(t, src, CodeUnconsumedSignal, diag.ConformanceDefault)
	if len(got) != 1 || !strings.Contains(got[0].Message, "ExternalEvent") {
		t.Fatalf("want a warning for the externally handled signal, got %+v", got)
	}
	if !IsLintCode(CodeUnconsumedSignal) || !IsOptInLint(CodeUnconsumedSignal) || len(WithoutLints(got, nil, nil)) != 0 {
		t.Fatal("unconsumed-signal must be an opt-in lint")
	}
	enabled := map[string]bool{CodeUnconsumedSignal: true}
	if len(WithoutLints(got, nil, enabled)) != 1 || len(WithoutLints(got, enabled, enabled)) != 0 {
		t.Fatal("enabling must report the lint unless explicitly disabled")
	}
}

func TestUnconsumedSignalLintSkipsLibraryAndFailedSend(t *testing.T) {
	const name = "a.sysml"
	const src = "package P { attribute def Ping; action emit { send Ping to self; } }"
	root := parser.New(source.New(name, []byte(src))).ParseFile()
	idx := newTestIndexFromDoc(name, root)
	ctx := NewContext(name, idx, nil)
	pass := UnconsumedSignalPass{}
	if got := pass.Run(ctx, name, root); len(got) != 1 {
		t.Fatalf("want one warning before filtering, got %+v", got)
	}
	ctx.SetFailures([]source.Span{{Offset: strings.LastIndex(src, "Ping"), Len: 4}})
	if got := pass.Run(ctx, name, root); len(got) != 0 {
		t.Fatalf("failed send got %+v", got)
	}
	idx.MarkLibraryDocument(name, symbols.LibraryDocument{Tier: symbols.TierLibrary})
	if got := pass.Run(NewContext(name, idx, nil), name, root); len(got) != 0 {
		t.Fatalf("library document got %+v", got)
	}
}
