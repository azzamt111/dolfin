package dol

import (
	"fmt"
	"strings"

	"dolfin/internal/element"
	"dolfin/internal/enbase"
)

var allowedModules = map[string]bool{
	"element":    true,
	"enbase":     true,
	"middleware": true,
}

var builtinRoots = map[string]bool{
	"time": true,
	"when": true,
}

// ValidationError reports a compile-time semantic, invariant, schema, or HTML binding error.
type ValidationError struct {
	File    string
	Pos     Position
	Message string
}

func (e *ValidationError) Error() string {
	if e.File != "" && e.Pos.Line > 0 {
		return fmt.Sprintf("%s:%s: %s", e.File, e.Pos, e.Message)
	}
	if e.File != "" {
		return fmt.Sprintf("%s: %s", e.File, e.Message)
	}
	return e.Message
}

// ValidateOptions supplies sibling HTML and enbase schema context for full static checks.
type ValidateOptions struct {
	Route     string
	PageIndex *element.PageIndex
	Schema    *enbase.Schema
}

// ValidateAndBuildFlow verifies all DOL invariants, module imports, HTML bindings,
// and enbase schema references for f, returning its pure mutation-graph .dolf FlowDoc.
func ValidateAndBuildFlow(f *File, opts ValidateOptions) (*FlowDoc, error) {
	if f == nil {
		return nil, &ValidationError{Message: "nil AST file"}
	}

	// 1. Validate imports (no unknown modules, no duplicate local aliases).
	importByAlias := make(map[string]string, len(f.Imports))
	elementAlias := ""
	enbaseAlias := ""
	middlewareAlias := ""

	for _, imp := range f.Imports {
		if !allowedModules[imp.Module] {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     imp.Pos,
				Message: fmt.Sprintf("unknown module %q (built-in modules: element, enbase, middleware)", imp.Module),
			}
		}
		local := imp.LocalName()
		if _, dup := importByAlias[local]; dup {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     imp.Pos,
				Message: fmt.Sprintf("duplicate import identifier %q", local),
			}
		}
		importByAlias[local] = imp.Module
		switch imp.Module {
		case "element":
			elementAlias = local
		case "enbase":
			enbaseAlias = local
		case "middleware":
			middlewareAlias = local
		}
	}

	if elementAlias == "" {
		return nil, &ValidationError{
			File:    f.Path,
			Message: `missing required "import element" declaration`,
		}
	}

	if len(f.Hooks) == 0 {
		return nil, &ValidationError{
			File:    f.Path,
			Message: "expected at least one element hook",
		}
	}

	// 2. Validate single-element ownership & at most one hook of each kind per file.
	ownerElementID := f.Hooks[0].ElementID
	seenHooks := make(map[string]bool)

	doc := &FlowDoc{
		Format:     DOLFlowFormat,
		Route:      opts.Route,
		ElementID:  ownerElementID,
		SourceFile: f.Path,
		AuditLog:   []AuditEntry{},
	}

	for _, hook := range f.Hooks {
		if hook.Receiver != elementAlias {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     hook.Pos,
				Message: fmt.Sprintf("hook receiver %q must match imported element module %q", hook.Receiver, elementAlias),
			}
		}
		if hook.ElementID != ownerElementID {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     hook.Pos,
				Message: fmt.Sprintf("a .dol file may target only one element (expected %q, got %q)", ownerElementID, hook.ElementID),
			}
		}
		if seenHooks[hook.HookName] {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     hook.Pos,
				Message: fmt.Sprintf("duplicate %s hook for element %q", hook.HookName, hook.ElementID),
			}
		}
		seenHooks[hook.HookName] = true

		if hook.HookName == "onRender" && hook.FormID != "" {
			return nil, &ValidationError{
				File:    f.Path,
				Pos:     hook.Pos,
				Message: fmt.Sprintf(".form(%q) is only valid on onClick, not onRender", hook.FormID),
			}
		}

		if opts.PageIndex != nil {
			if err := opts.PageIndex.ValidateHook(hook.ElementID, hook.HookName, hook.FormID); err != nil {
				return nil, &ValidationError{
					File:    f.Path,
					Pos:     hook.Pos,
					Message: err.Error(),
				}
			}
		}

		hookFlow, err := validateHookAndBuildDAG(
			f.Path,
			hook,
			importByAlias,
			elementAlias,
			enbaseAlias,
			middlewareAlias,
			opts,
		)
		if err != nil {
			return nil, err
		}
		doc.Hooks = append(doc.Hooks, hookFlow)
	}

	return doc, nil
}

func validateHookAndBuildDAG(
	filePath string,
	hook ElementHook,
	importByAlias map[string]string,
	elementAlias, enbaseAlias, middlewareAlias string,
	opts ValidateOptions,
) (HookFlow, error) {
	hf := HookFlow{
		Hook:   hook.HookName,
		FormID: hook.FormID,
	}

	// Single-assignment immutable binding store Sigma: binding -> FlowNode ID.
	boundNode := make(map[string]string)
	formFieldSet := make(map[string]bool)
	forwardTargetSet := make(map[string]bool)
	nextStepID := 0

	addNode := func(n FlowNode) string {
		nextStepID++
		n.ID = fmt.Sprintf("s%d", nextStepID)
		hf.Nodes = append(hf.Nodes, n)
		return n.ID
	}

	addEdge := func(from, to, varName, kind string) {
		if from == "" || to == "" || from == to {
			return
		}
		hf.Edges = append(hf.Edges, FlowEdge{
			From: from,
			To:   to,
			Var:  varName,
			Kind: kind,
		})
	}

	for _, stmt := range hook.Statements {
		// Validate all identifier references first.
		refs := make(map[string]bool)
		if err := validateExprReferences(filePath, stmt.Expr, importByAlias, boundNode, refs); err != nil {
			return HookFlow{}, err
		}

		chain, ok := stmt.Chain()
		if !ok {
			continue
		}

		rootIdent, rootIsIdent := chain.Root.(*IdentExpr)
		enTable, enCol := "", ""

		// 1. Validate enbase schema traversal when root is enbase.
		if rootIsIdent && enbaseAlias != "" && rootIdent.Name == enbaseAlias {
			var err error
			enTable, enCol, err = validateEnbaseChain(filePath, chain, opts.Schema)
			if err != nil {
				return HookFlow{}, err
			}
		}

		// 2. Validate element.get("<field>").value() form reads.
		isFormValRead := false
		formFieldID := ""
		if rootIsIdent && rootIdent.Name == elementAlias {
			fid, okRead, err := inspectElementValueRead(filePath, chain)
			if err != nil {
				return HookFlow{}, err
			}
			if okRead {
				if hook.HookName != "onClick" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     stmt.Pos,
						Message: fmt.Sprintf("element.get(%q).value() is only valid inside a form-flagged onClick hook", fid),
					}
				}
				if hook.FormID == "" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     stmt.Pos,
						Message: fmt.Sprintf("element.get(%q).value() requires .form(\"<form_id>\") on onClick", fid),
					}
				}
				if opts.PageIndex != nil {
					if err := opts.PageIndex.ValidateFormField(hook.FormID, fid); err != nil {
						return HookFlow{}, &ValidationError{
							File:    filePath,
							Pos:     stmt.Pos,
							Message: err.Error(),
						}
					}
				}
				if !formFieldSet[fid] {
					formFieldSet[fid] = true
					hf.FormFields = append(hf.FormFields, fid)
				}
				isFormValRead = true
				formFieldID = fid
			}
		}

		// 3. Validate all call-level hook/invariant rules BEFORE emitting graph steps.
		for _, step := range chain.Steps {
			call, isCall := step.(*CallStep)
			if !isCall {
				continue
			}
			switch call.Name {
			case "render":
				if hook.HookName == "onClick" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.render() is prohibited inside onClick (onClick executes actions; use .forwardToElement("<id>") to update a field)`,
					}
				}
				if len(call.Args) != 0 {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: ".render() takes no arguments",
					}
				}
			case "forwardToElement":
				if hook.HookName == "onRender" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.forwardToElement(...) is only valid inside onClick; use .render() inside onRender`,
					}
				}
				if len(call.Args) != 1 {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.forwardToElement("<element_id>") requires exactly 1 string argument`,
					}
				}
				targetLit, ok := call.Args[0].(*StringLit)
				if !ok || strings.TrimSpace(targetLit.Value) == "" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.forwardToElement(...) argument must be a non-empty element ID string literal`,
					}
				}
				if opts.PageIndex != nil {
					if err := opts.PageIndex.ValidateForwardTarget(targetLit.Value); err != nil {
						return HookFlow{}, &ValidationError{
							File:    filePath,
							Pos:     call.Pos,
							Message: err.Error(),
						}
					}
				}
				if !forwardTargetSet[targetLit.Value] {
					forwardTargetSet[targetLit.Value] = true
					hf.ForwardTargets = append(hf.ForwardTargets, targetLit.Value)
				}
			case "forwardAs":
				if len(call.Args) != 1 {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.forwardAs(<ident>) requires exactly 1 identifier argument`,
					}
				}
				ident, ok := call.Args[0].(*IdentExpr)
				if !ok {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: `.forwardAs(...) requires a bare identifier name`,
					}
				}
				if _, exists := boundNode[ident.Name]; exists {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     ident.Pos,
						Message: fmt.Sprintf("single-assignment violation (Invariant 2.2): identifier %q is already bound in this %s hook", ident.Name, hook.HookName),
					}
				}
				if _, isImp := importByAlias[ident.Name]; isImp {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     ident.Pos,
						Message: fmt.Sprintf("cannot bind %q with forwardAs: shadows imported module", ident.Name),
					}
				}
			case "setSession":
				if hook.HookName == "onRender" {
					return HookFlow{}, &ValidationError{
						File:    filePath,
						Pos:     call.Pos,
						Message: "md.setSession(...) is an execution action and belongs in onClick",
					}
				}
			}
		}

		// 4. Emit atomic mutation nodes & directed edges directly from the AST (no raw script rows!).
		prevID := ""
		stepStart := 0

		if isFormValRead {
			prevID = addNode(FlowNode{Op: "#" + formFieldID, Role: "module"})
			stepStart = 1 // keep .value() as next mutation step
		} else if rootIsIdent {
			if existingID, ok := boundNode[rootIdent.Name]; ok {
				// Continue directly from the existing forwardAs binding node!
				prevID = existingID
			} else {
				prevID = addNode(FlowNode{Op: rootIdent.Name, Role: "module"})
			}
		} else {
			prevID = addNode(FlowNode{Op: FormatExpr(chain.Root), Role: "module"})
		}

		var queryParts []string
		flushQuery := func() {
			if len(queryParts) == 0 {
				return
			}
			qID := addNode(FlowNode{
				Op:           strings.Join(queryParts, "."),
				Role:         "query",
				SourceTable:  enTable,
				SourceColumn: enCol,
			})
			addEdge(prevID, qID, "", "flow")
			prevID = qID
			queryParts = nil
		}

		for i := stepStart; i < len(chain.Steps); i++ {
			step := chain.Steps[i]

			if prop, isProp := step.(*PropStep); isProp {
				queryParts = append(queryParts, prop.Name)
				continue
			}

			call := step.(*CallStep)
			switch call.Name {
			case "getUserSession":
				// Compact mutation: md ---> userSession (when followed by forwardAs).
				if i+1 < len(chain.Steps) {
					if nextCall, ok := chain.Steps[i+1].(*CallStep); ok && nextCall.Name == "forwardAs" {
						continue
					}
				}
				id := addNode(FlowNode{Op: "getUserSession()", Role: "op"})
				addEdge(prevID, id, "", "flow")
				prevID = id

			case "where", "is":
				queryParts = append(queryParts, formatCallStep(call))

			case "decrypt", "authenticate":
				flushQuery()
				opID := addNode(FlowNode{Op: call.Name, Role: "op"})
				addEdge(prevID, opID, "", "flow")
				// Attach cross-lane input edges for every bound variable argument!
				for _, arg := range call.Args {
					if ident, ok := arg.(*IdentExpr); ok {
						if srcID, bound := boundNode[ident.Name]; bound {
							addEdge(srcID, opID, ident.Name, "input")
						}
					}
				}
				prevID = opID

			case "forwardAs":
				flushQuery()
				ident := call.Args[0].(*IdentExpr)
				bID := addNode(FlowNode{
					Op:       ident.Name,
					Role:     "binding",
					Binding:  ident.Name,
					Redacted: isSensitiveBinding(ident.Name),
				})
				addEdge(prevID, bID, "", "flow")
				boundNode[ident.Name] = bID
				prevID = bID

			case "render":
				flushQuery()
				sID := addNode(FlowNode{
					Op:      "render",
					Role:    "sink",
					Binding: "#" + hook.ElementID,
					Target:  "#" + hook.ElementID,
				})
				addEdge(prevID, sID, "", "flow")
				prevID = sID

			case "forwardToElement":
				flushQuery()
				targetID := call.Args[0].(*StringLit).Value
				// If chained before forwardAs (e.g., md.authenticate().onFail().forwardToElement("login_error").forwardAs(userSession)),
				// emit a side sink branch without replacing prevID!
				hasLaterForwardAs := false
				for j := i + 1; j < len(chain.Steps); j++ {
					if c2, ok := chain.Steps[j].(*CallStep); ok && c2.Name == "forwardAs" {
						hasLaterForwardAs = true
						break
					}
				}
				sID := addNode(FlowNode{
					Op:      "→ #" + targetID,
					Role:    "sink",
					Binding: "#" + targetID,
					Target:  "#" + targetID,
				})
				if hasLaterForwardAs {
					addEdge(prevID, sID, "onFail", "input")
				} else {
					addEdge(prevID, sID, "", "flow")
					prevID = sID
				}

			case "onFail", "logAudit":
				// Metadata modifier attached to preceding op/fallback; kept compact in graphical flow.
				continue

			case "setSession":
				flushQuery()
				aID := addNode(FlowNode{Op: "setSession", Role: "action"})
				addEdge(prevID, aID, "", "flow")
				for _, arg := range call.Args {
					if ident, ok := arg.(*IdentExpr); ok {
						if srcID, bound := boundNode[ident.Name]; bound {
							addEdge(srcID, aID, ident.Name, "input")
						}
					}
				}
				prevID = aID

			case "redirect":
				flushQuery()
				rID := addNode(FlowNode{Op: formatCallStep(call), Role: "sink"})
				addEdge(prevID, rID, "", "flow")
				prevID = rID

			case "trim", "toUpper", "toLower", "value":
				flushQuery()
				tID := addNode(FlowNode{Op: call.Name + "()", Role: "transform"})
				addEdge(prevID, tID, "", "flow")
				prevID = tID

			default:
				flushQuery()
				oID := addNode(FlowNode{Op: formatCallStep(call), Role: "op"})
				addEdge(prevID, oID, "", "flow")
				for _, arg := range call.Args {
					if ident, ok := arg.(*IdentExpr); ok {
						if srcID, bound := boundNode[ident.Name]; bound {
							addEdge(srcID, oID, ident.Name, "input")
						}
					}
				}
				prevID = oID
			}
		}
		flushQuery()
	}

	return hf, nil
}

func formatCallStep(call *CallStep) string {
	var b strings.Builder
	b.WriteString(call.Name)
	b.WriteByte('(')
	for i, arg := range call.Args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(FormatExpr(arg))
	}
	b.WriteByte(')')
	return b.String()
}

// validateExprReferences verifies every identifier referenced in an expression
// resolves to an imported module, a previously bound forwardAs variable, or a
// DOL built-in, while recording variable dependencies into refs.
func validateExprReferences(
	filePath string,
	expr Expr,
	importByAlias map[string]string,
	boundNode map[string]string,
	refs map[string]bool,
) error {
	switch e := expr.(type) {
	case *IdentExpr:
		if _, ok := boundNode[e.Name]; ok {
			refs[e.Name] = true
			return nil
		}
		if _, ok := importByAlias[e.Name]; ok {
			return nil
		}
		if builtinRoots[e.Name] {
			return nil
		}
		return &ValidationError{
			File:    filePath,
			Pos:     e.Pos,
			Message: fmt.Sprintf("unbound identifier %q (not imported and not bound by an earlier .forwardAs)", e.Name),
		}

	case *StringLit, *DecimalLit, *BoolLit:
		return nil

	case *UnaryExpr:
		return validateExprReferences(filePath, e.X, importByAlias, boundNode, refs)

	case *BinaryExpr:
		if err := validateExprReferences(filePath, e.Left, importByAlias, boundNode, refs); err != nil {
			return err
		}
		return validateExprReferences(filePath, e.Right, importByAlias, boundNode, refs)

	case *ChainExpr:
		if err := validateExprReferences(filePath, e.Root, importByAlias, boundNode, refs); err != nil {
			return err
		}
		for _, step := range e.Steps {
			call, ok := step.(*CallStep)
			if !ok {
				continue
			}
			// Arguments to .where(<col>) and .forwardAs(<newIdent>) are column/binding names, not value refs.
			if call.Name == "where" || call.Name == "forwardAs" {
				continue
			}
			for _, arg := range call.Args {
				if err := validateExprReferences(filePath, arg, importByAlias, boundNode, refs); err != nil {
					return err
				}
			}
		}
		return nil

	default:
		return nil
	}
}

func validateEnbaseChain(filePath string, chain *ChainExpr, schema *enbase.Schema) (string, string, error) {
	if len(chain.Steps) == 0 {
		return "", "", &ValidationError{
			File:    filePath,
			Pos:     chain.Pos,
			Message: "enbase expression must begin with .decrypt(userSession)",
		}
	}
	firstCall, ok := chain.Steps[0].(*CallStep)
	if !ok || firstCall.Name != "decrypt" || len(firstCall.Args) != 1 {
		return "", "", &ValidationError{
			File:    filePath,
			Pos:     chain.Steps[0].Position(),
			Message: "enbase access requires explicit session decryption: en.decrypt(userSession).<table>...",
		}
	}
	if len(chain.Steps) < 2 {
		return "", "", &ValidationError{
			File:    filePath,
			Pos:     firstCall.Pos,
			Message: "expected table name after en.decrypt(userSession)",
		}
	}
	tableProp, ok := chain.Steps[1].(*PropStep)
	if !ok {
		return "", "", &ValidationError{
			File:    filePath,
			Pos:     chain.Steps[1].Position(),
			Message: "expected table identifier property after en.decrypt(userSession)",
		}
	}
	tableName := tableProp.Name
	colName := ""

	var tblSchema enbase.TableSchema
	hasSchema := schema != nil
	if hasSchema {
		ts, exists := schema.Tables[tableName]
		if !exists {
			return "", "", &ValidationError{
				File:    filePath,
				Pos:     tableProp.Pos,
				Message: fmt.Sprintf("unknown enbase table %q (not declared in enbase/schema.yaml)", tableName),
			}
		}
		tblSchema = ts
	}

	stepStart := 2
	if len(chain.Steps) > 2 {
		if colProp, ok := chain.Steps[2].(*PropStep); ok {
			colName = colProp.Name
			if hasSchema {
				if _, exists := tblSchema.Columns[colName]; !exists {
					return "", "", &ValidationError{
						File:    filePath,
						Pos:     colProp.Pos,
						Message: fmt.Sprintf("unknown column %q on enbase table %q (not declared in enbase/schema.yaml)", colName, tableName),
					}
				}
			}
			stepStart = 3
		}
	}

	// Validate any .where(<col>) filter columns against schema.yaml.
	for i := stepStart; i < len(chain.Steps); i++ {
		call, ok := chain.Steps[i].(*CallStep)
		if !ok || call.Name != "where" {
			continue
		}
		if len(call.Args) != 1 {
			return "", "", &ValidationError{
				File:    filePath,
				Pos:     call.Pos,
				Message: ".where(<column>) requires exactly 1 column identifier",
			}
		}
		colIdent, ok := call.Args[0].(*IdentExpr)
		if !ok {
			return "", "", &ValidationError{
				File:    filePath,
				Pos:     call.Pos,
				Message: ".where(...) argument must be a column identifier",
			}
		}
		if hasSchema {
			if _, exists := tblSchema.Columns[colIdent.Name]; !exists {
				return "", "", &ValidationError{
					File:    filePath,
					Pos:     colIdent.Pos,
					Message: fmt.Sprintf("unknown filter column %q in .where() on table %q", colIdent.Name, tableName),
				}
			}
		}
	}

	return tableName, colName, nil
}

func inspectElementValueRead(filePath string, chain *ChainExpr) (string, bool, error) {
	if len(chain.Steps) < 2 {
		return "", false, nil
	}
	getCall, ok := chain.Steps[0].(*CallStep)
	if !ok || getCall.Name != "get" {
		return "", false, nil
	}
	valCall, ok := chain.Steps[1].(*CallStep)
	if !ok || valCall.Name != "value" {
		return "", false, nil
	}
	if len(getCall.Args) != 1 {
		return "", false, &ValidationError{
			File:    filePath,
			Pos:     getCall.Pos,
			Message: `element.get("<field_id>") requires exactly 1 string argument`,
		}
	}
	fieldLit, ok := getCall.Args[0].(*StringLit)
	if !ok || strings.TrimSpace(fieldLit.Value) == "" {
		return "", false, &ValidationError{
			File:    filePath,
			Pos:     getCall.Pos,
			Message: `element.get(...) argument must be a non-empty field ID string literal`,
		}
	}
	return fieldLit.Value, true, nil
}
