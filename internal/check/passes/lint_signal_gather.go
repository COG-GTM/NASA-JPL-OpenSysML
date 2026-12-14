package passes

import (
	"maps"
	"slices"
	"strings"

	"github.com/Open-MBEE/OpenSysML/internal/check/passes/kit"
	"github.com/Open-MBEE/OpenSysML/internal/semantic/symbols"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/ast"
)

type signalNames struct {
	sent, consumed map[string]bool
}

func signalCandidates(union kit.CountSet[string], local map[string]bool) []string {
	names := slices.Collect(maps.Keys(union))
	for name := range local {
		if !union.Has(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// gatherSignals collects both sides in one walk, including accepts nested in actions.
func gatherSignals(ctx *Context, root *symbols.Scope) signalNames {
	names := signalNames{sent: map[string]bool{}, consumed: map[string]bool{}}
	for _, at := range kit.ScopedNodes(ctx, root) {
		if send, ok := at.Node.(*ast.SendStatement); ok {
			gatherSentSignals(ctx, at.Scope, send, names.sent)
		} else {
			noteConsumedSignals(ctx, at, names.consumed)
		}
	}
	return names
}

// signalUnion counts signal names per workspace document, read by name.
type signalUnion struct {
	perDoc         map[string]signalNames
	sent, consumed kit.CountSet[string]
}

func newSignalUnion() *signalUnion {
	return &signalUnion{
		perDoc:   map[string]signalNames{},
		sent:     kit.CountSet[string]{},
		consumed: kit.CountSet[string]{},
	}
}

const signalUnionPrefix = "\x00signals/"

// Suggestions depend on the entire set of sent or consumed names.
const signalAnySentName = signalUnionPrefix + "any"
const signalAnyConsumedName = signalUnionPrefix + "any-consumed"

func signalSentName(name string) string     { return signalUnionPrefix + "sent/" + name }
func signalConsumedName(name string) string { return signalUnionPrefix + "consumed/" + name }

// signalUnionOf returns the workspace-wide union of signal names.
func signalUnionOf(ctx *Context) *signalUnion {
	return ctx.Gathers().UnionOf(ctx, "signals", func() kit.Regatherer {
		return newSignalUnion()
	}).(*signalUnion)
}

// Regather replaces doc's contribution and invalidates reads of changed names.
func (u *signalUnion) Regather(ctx *Context, g *Gathers, doc string, changed map[string]bool) {
	old := u.perDoc[doc]
	var cur signalNames
	if g.Gathered(doc) {
		g.Gather(ctx, doc, func(root *symbols.Scope) {
			cur = gatherSignals(ctx, root)
			if rec := ctx.Index.Gathered(doc); rec != nil {
				for _, name := range rec.SentSignals {
					cur.sent[name] = true
				}
				for _, name := range rec.ConsumedSignals {
					cur.consumed[name] = true
				}
			}
		})
		u.perDoc[doc] = cur
	} else {
		delete(u.perDoc, doc)
	}
	moveSignals(u.sent, old.sent, cur.sent, signalSentName, signalAnySentName, changed)
	moveSignals(u.consumed, old.consumed, cur.consumed, signalConsumedName, signalAnyConsumedName, changed)
}

func moveSignals(set kit.CountSet[string], old, cur map[string]bool, key func(string) string, anyKey string, changed map[string]bool) {
	moved := map[string]bool{}
	kit.Move(set, old, cur, key, moved)
	if changed != nil {
		for name := range moved {
			changed[name] = true
		}
		if len(moved) > 0 {
			changed[anyKey] = true
		}
	}
}

// Contributors implements kit.ContributorNamer for the requested side of the union.
func (u *signalUnion) Contributors(name string) ([]string, bool) {
	if !strings.HasPrefix(name, signalUnionPrefix) {
		return nil, false
	}
	var out []string
	// An alias can change which signal an unchanged accept consumes.
	signal, specific := strings.CutPrefix(name, signalConsumedName(""))
	for doc, names := range u.perDoc {
		var contributes bool
		switch {
		case specific:
			contributes = names.consumed[signal]
		case name == signalAnyConsumedName:
			contributes = len(names.consumed) > 0
		default:
			contributes = len(names.sent) > 0
		}
		if contributes {
			out = append(out, doc)
		}
	}
	return out, true
}
