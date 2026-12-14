package passes

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Open-MBEE/OpenSysML/internal/check/passes/kit"
	"github.com/Open-MBEE/OpenSysML/internal/ir/lower"
	"github.com/Open-MBEE/OpenSysML/internal/semantic/suggest"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/ast"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/diag"
)

// UnconsumedSignalPass warns about sends with no matching trigger in the model.
// It is opt-in because a model can exchange signals with external clients.
type UnconsumedSignalPass struct{}

// Level reports the name-resolution level.
func (UnconsumedSignalPass) Level() PassLevel { return LevelNameResolution }

// Run checks each send against the consumers in the entire workspace.
func (UnconsumedSignalPass) Run(ctx *Context, name string, root *ast.RootNamespace) []diag.Diagnostic {
	if ctx == nil || ctx.Index == nil || root == nil || ctx.Index.IsLibraryDocument(name) {
		return nil
	}
	rootScope := ctx.Index.DocumentRoot(name)
	if rootScope == nil {
		return nil
	}
	consumed := signalUnionOf(ctx).consumed
	var local map[string]bool
	if !ctx.Gathers().Has(name) {
		local = gatherSignals(ctx, rootScope).consumed
	}
	hasConsumer := func(signal string) bool {
		ctx.Resolver().ReadName(signalConsumedName(signal))
		return consumed.Has(signal) || local[signal]
	}
	var diags []diag.Diagnostic
	var candidates []string
	sent := map[string]bool{}
	for _, at := range kit.ScopedNodes(ctx, rootScope) {
		send, ok := at.Node.(*ast.SendStatement)
		if !ok || ctx.DownstreamOfFailure(send) {
			continue
		}
		clear(sent)
		gatherSentSignals(ctx, at.Scope, send, sent)
		// A computed payload may have several possible types. Warn only if
		// none of them can be consumed, and only once per send.
		names := slices.Sorted(maps.Keys(sent))
		if len(names) == 0 || slices.ContainsFunc(names, hasConsumer) {
			continue
		}
		message := send.Message
		if message == nil {
			message = lower.SendPayload(send)
		}
		if path := lower.FeaturePath(message); path != "" && hasConsumer(eventPrefix+path) {
			continue
		}
		if candidates == nil {
			ctx.Resolver().ReadName(signalAnyConsumedName)
			candidates = signalCandidates(consumed, local)
			candidates = slices.DeleteFunc(candidates, func(name string) bool {
				return strings.HasPrefix(name, eventPrefix)
			})
		}
		payload := suggest.OrList(names)
		msg := fmt.Sprintf("no `accept` or `when` trigger in the model consumes the signal %s sent here", payload)
		var nearby []string
		for _, signal := range names {
			nearby = append(nearby, suggest.Nearest(signal, candidates)...)
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.SeverityWarning,
			Span:     send.Span(),
			Message:  suggest.With(msg, payload, nearby),
			Code:     CodeUnconsumedSignal,
			Source:   lintSource,
		})
	}
	return diags
}

// An event subset matches a feature path, not every message of its type.
const eventPrefix = "\x00event/"

func noteAcceptedEvent(target ast.Node, consumed map[string]bool) {
	if path := lower.FeaturePath(target); path != "" {
		consumed[eventPrefix+path] = true
	}
}

// noteConsumedSignals reads the payload, never the port named by via.
// Both transitions and action accepts contain an IsAccept payload usage.
func noteConsumedSignals(ctx *Context, at kit.ScopedNode, consumed map[string]bool) {
	switch n := at.Node.(type) {
	case *ast.TransitionMember:
		if name := ast.SimpleName(n.Trigger); name != "" {
			consumed[name] = true
		}
	case *ast.Usage:
		if !n.IsAccept || n.Value != nil {
			return
		}
		for _, rel := range n.Relationships {
			if rel == nil {
				continue
			}
			switch rel.Kind {
			case ast.RelTyping:
				noteSentDefinition(ctx, at.Scope, ast.AsQualifiedName(rel.Target), consumed)
			case ast.RelSubsets, ast.RelRedefines, ast.RelSpecializes, ast.RelReferences:
				noteAcceptedEvent(rel.Target, consumed)
			}
		}
	case *ast.AcceptEvent:
		noteSentDefinition(ctx, at.Scope, n.SignalType, consumed)
		noteAcceptedEvent(n.Subsets, consumed)
	case *ast.AcceptActionUsage:
		noteSentDefinition(ctx, at.Scope, n.ParamType, consumed)
	}
}
