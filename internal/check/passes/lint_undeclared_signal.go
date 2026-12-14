package passes

import (
	"fmt"
	"strings"

	"github.com/Open-MBEE/OpenSysML/internal/check/passes/kit"
	"github.com/Open-MBEE/OpenSysML/internal/ir/lower"
	"github.com/Open-MBEE/OpenSysML/internal/semantic/semantics"
	"github.com/Open-MBEE/OpenSysML/internal/semantic/suggest"
	"github.com/Open-MBEE/OpenSysML/internal/semantic/symbols"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/ast"
	"github.com/Open-MBEE/OpenSysML/internal/syntax/diag"
)

// UndeclaredSignalPass warns when a transition's `when <name>` names neither a
// declaration visible where it is written nor a signal any `send` of the model
// sends. Such a name is matched against injected
// signals by name alone (see resolve.Resolver.resolveTrigger), so a misspelling
// would otherwise wait for a signal nothing sends.
type UndeclaredSignalPass struct{}

// Level reports the name-resolution level: what the trigger's name reaches is
// all it reads.
func (UndeclaredSignalPass) Level() PassLevel { return LevelNameResolution }

// Run checks the signal triggers of one workspace document.
func (UndeclaredSignalPass) Run(ctx *Context, name string, root *ast.RootNamespace) []diag.Diagnostic {
	if ctx == nil || ctx.Index == nil || root == nil || ctx.Index.IsLibraryDocument(name) {
		return nil
	}
	rootScope := ctx.Index.DocumentRoot(name)
	if rootScope == nil {
		return nil
	}
	c := &signalLint{ctx: ctx, union: signalUnionOf(ctx)}
	if !ctx.Gathers().Has(name) {
		c.local = gatherSignals(ctx, rootScope).sent
	}
	for _, at := range kit.ScopedNodes(ctx, rootScope) {
		if n, ok := at.Node.(*ast.TransitionMember); ok {
			if ref, ok := n.Trigger.(*ast.FeatureReference); ok && ref.Name != nil {
				c.check(at.Scope, "when", ref.Name)
			}
		}
	}
	return c.diags
}

type signalLint struct {
	ctx   *Context
	union *signalUnion
	local map[string]bool
	diags []diag.Diagnostic
}

// check reports the signal name qn written after keyword in scope when it
// reaches no declaration and no send sends it.
func (c *signalLint) check(scope *symbols.Scope, keyword string, qn *ast.QualifiedName) {
	if len(qn.Parts) == 0 || c.ctx.DownstreamOfFailure(qn) {
		return
	}
	if _, ok := c.ctx.Resolver().ReadQualified(scope, qn).Symbol(); ok {
		return
	}
	// The runtime matches a trigger by the last segment of what it names.
	name := qn.Parts[len(qn.Parts)-1].Text
	if c.sent(name) {
		return
	}
	written := qnText(qn)
	msg := fmt.Sprintf(
		"`%s %s` names no declaration visible here and no signal the model sends, so only a signal injected by that name triggers it",
		keyword, written)
	c.diags = append(c.diags, diag.Diagnostic{
		Severity: diag.SeverityWarning,
		Span:     qn.Span(),
		Message:  c.ctx.Resolver().SuggestName(msg, scope, name, qn, suggest.Nearest(name, c.sentNames())),
		Code:     CodeUndeclaredSignal,
		Source:   lintSource,
	})
}

func (c *signalLint) sent(name string) bool {
	c.ctx.Resolver().ReadName(signalSentName(name))
	return c.union.sent.Has(name) || c.local[name]
}

// sentNames lists every signal name the model sends, for suggestions.
func (c *signalLint) sentNames() []string {
	c.ctx.Resolver().ReadName(signalAnySentName)
	return signalCandidates(c.union.sent, c.local)
}

// qnText spells a qualified name as written.
func qnText(qn *ast.QualifiedName) string {
	parts := make([]string, len(qn.Parts))
	for i, part := range qn.Parts {
		parts[i] = part.Text
	}
	return strings.Join(parts, "::")
}

// gatherSentSignals records the possible signal names and returns the feature
// sent as an event, if any. A written message takes precedence over the body.
func gatherSentSignals(ctx *Context, scope *symbols.Scope, send *ast.SendStatement, sent map[string]bool) ast.Node {
	if send.Message != nil {
		return noteSentSignal(ctx, scope, send.Message, sent)
	}
	event := noteSentSignal(ctx, kit.BodyScope(scope, send), lower.SendPayload(send), sent)
	if param := lower.SendPayloadParameter(send); param != nil {
		for _, rel := range param.Relationships {
			if rel != nil && rel.Kind == ast.RelTyping {
				noteSentName(rel.Target, sent)
			}
		}
	}
	return event
}

// noteSentSignal records the payload's types and identifies its event reference.
func noteSentSignal(ctx *Context, scope *symbols.Scope, expr ast.Node, sent map[string]bool) ast.Node {
	switch e := expr.(type) {
	case nil:
		return nil
	case *ast.ConstructorExpr:
		noteSentDefinition(ctx, scope, e.Type, sent)
	case *ast.InvocationExpr:
		return noteSentInvocation(ctx, scope, e, sent)
	case *ast.QualifiedName, *ast.FeatureReference, *ast.FeatureChainExpr:
		return noteSentReference(ctx, scope, e, sent)
	default:
		for _, name := range ctx.Model().SentScalarTypes(scope, e) {
			sent[name] = true
		}
	}
	return nil
}

// noteSentInvocation records what an invoked message sends: the definition
// invoked, or a calculation's value typed by its result.
func noteSentInvocation(ctx *Context, scope *symbols.Scope, e *ast.InvocationExpr, sent map[string]bool) ast.Node {
	if e.Operand != nil || e.Type == nil {
		return nil
	}
	model := ctx.Model()
	sel := model.SelectCall(scope, e, semantics.PerformsBehavior)
	if !model.CallsCalc(sel) {
		return noteSentDefinition(ctx, scope, e.Type, sent)
	}
	for _, called := range selectedCalcs(sel) {
		noteTypeNames(model.DeclaredTypes(model.ResultParameterOf(called)), sent)
	}
	return nil
}

// noteSentReference records what a referenced element sends: a definition by
// name, a feature by its value's scalar type, else by its type.
func noteSentReference(ctx *Context, scope *symbols.Scope, e ast.Node, sent map[string]bool) ast.Node {
	sym := signalTarget(ctx, scope, e)
	if sym == nil {
		noteSentName(e, sent)
		return nil
	}
	if isDefinition(sym) {
		sent[sym.Name] = true
		return nil
	}
	if scalars := ctx.Model().SentScalarTypes(scope, e); len(scalars) > 0 {
		for _, name := range scalars {
			sent[name] = true
		}
	} else {
		noteTypeNames(ctx.Model().DeclaredTypes(sym), sent)
	}
	return sentEventReference(sym, e)
}

func noteTypeNames(types []*symbols.Symbol, sent map[string]bool) {
	for _, typ := range types {
		if typ != nil && typ.Name != "" {
			sent[typ.Name] = true
		}
	}
}

// noteSentDefinition records the definition a constructed or invoked message
// names, through any alias, or the name as written where it names none.
func noteSentDefinition(ctx *Context, scope *symbols.Scope, name *ast.QualifiedName, sent map[string]bool) ast.Node {
	if name == nil {
		return nil
	}
	sym := signalTarget(ctx, scope, name)
	if isDefinition(sym) {
		sent[sym.Name] = true
		return nil
	}
	noteSentName(name, sent)
	return sentEventReference(sym, name)
}

func signalTarget(ctx *Context, scope *symbols.Scope, ref ast.Node) *symbols.Symbol {
	sym, ok := ctx.Resolver().ResolveTarget(scope, ref)
	if !ok || sym == nil {
		return nil
	}
	return ctx.Resolver().AliasedElement(sym)
}

// Only a feature can match an event subset. A definition sends its type.
func sentEventReference(sym *symbols.Symbol, ref ast.Node) ast.Node {
	if sym != nil && sym.IsFeature() {
		return ref
	}
	return nil
}

// isDefinition reports whether sym is a named definition, which a message is typed by.
func isDefinition(sym *symbols.Symbol) bool {
	if sym == nil || sym.Name == "" {
		return false
	}
	_, ok := sym.DefinitionKind()
	return ok
}

// noteSentName records the last segment of a name written in a send.
// selectedCalcs is what a call of a calculation may run: the one selected, or
// every tied candidate when the arguments' values choose.
func selectedCalcs(sel *semantics.InvocationSelection) []*symbols.Symbol {
	if sel.Ambiguous {
		return sel.Tied
	}
	return []*symbols.Symbol{sel.Called()}
}

func noteSentName(node ast.Node, sent map[string]bool) {
	var qn *ast.QualifiedName
	switch n := node.(type) {
	case *ast.QualifiedName:
		qn = n
	case *ast.FeatureReference:
		qn = n.Name
	case *ast.FeatureChainExpr:
		qn = n.Member
	}
	if qn != nil && len(qn.Parts) > 0 {
		if name := qn.Parts[len(qn.Parts)-1].Text; name != "" {
			sent[name] = true
		}
	}
}
