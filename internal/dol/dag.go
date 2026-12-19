package dol

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

const DOLFlowFormat = "dolf-v1"

// FlowNode represents one atomic mutation or dataflow vertex v in G = (V, E).
// .dolf intentionally stores only structured mutation steps—never raw .dol script lines.
type FlowNode struct {
	ID           string `json:"id"`
	Op           string `json:"op"`                     // Graphical step label (e.g. "md", "userSession", "decrypt", "loans.amount.where(createdAt).is(time.now)", "trim()", "render")
	Role         string `json:"role"`                   // "module" | "op" | "query" | "binding" | "transform" | "action" | "sink"
	Binding      string `json:"binding,omitempty"`      // Variable name when Role=="binding", or "#elementId" for sinks
	Target       string `json:"target,omitempty"`       // Target HTML element (e.g. "#loan_amount", "#login_error")
	SourceTable  string `json:"sourceTable,omitempty"`  // Originating enbase table
	SourceColumn string `json:"sourceColumn,omitempty"` // Originating enbase column
	Redacted     bool   `json:"redacted,omitempty"`
	Value        string `json:"value,omitempty"`
}

// FlowEdge represents a directed mutation/dependency edge (u, v) in G = (V, E).
type FlowEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Var  string `json:"var,omitempty"`  // Set when flowing a named forwardAs variable
	Kind string `json:"kind,omitempty"` // "flow" (same-lane sequence) | "input" (cross-lane variable drop-in)
}

// HookFlow captures the pure mutation graph G = (V, E) for a single onRender or onClick hook.
type HookFlow struct {
	Hook           string     `json:"hook"`
	FormID         string     `json:"formId,omitempty"`
	FormFields     []string   `json:"formFields,omitempty"`
	ForwardTargets []string   `json:"forwardTargets,omitempty"`
	Nodes          []FlowNode `json:"nodes"`
	Edges          []FlowEdge `json:"edges"`
}

// AuditEntry mirrors an append-only regulatory audit log entry A attached to a receipt.
type AuditEntry struct {
	Timestamp     string `json:"timestamp,omitempty"`
	Action        string `json:"action"`
	Scope         string `json:"scope,omitempty"`
	Table         string `json:"table,omitempty"`
	Column        string `json:"column,omitempty"`
	FallbackValue string `json:"fallbackValue,omitempty"`
	Message       string `json:"message,omitempty"`
}

// FlowDoc is the serializable .dolf (DOL-Flow) pure mutation graph and
// cryptographic execution receipt for a single .dol element cell.
type FlowDoc struct {
	Format           string       `json:"format"`
	Route            string       `json:"route"`
	ElementID        string       `json:"elementId"`
	SourceFile       string       `json:"sourceFile"`
	Hooks            []HookFlow   `json:"hooks"`
	AuditLog         []AuditEntry `json:"auditLog"`
	ReceiptSignature string       `json:"receiptSignature,omitempty"`
}

// SetRuntimeValue attaches a runtime value to matching binding or sink nodes
// inside hookName, automatically masking sensitive bindings as "[REDACTED]".
func (d *FlowDoc) SetRuntimeValue(hookName, binding, value string) {
	for hi := range d.Hooks {
		if d.Hooks[hi].Hook != hookName {
			continue
		}
		for ni := range d.Hooks[hi].Nodes {
			n := &d.Hooks[hi].Nodes[ni]
			if n.Binding == binding || (n.Target != "" && n.Target == binding) {
				if n.Redacted {
					n.Value = "[REDACTED]"
				} else {
					n.Value = value
				}
			}
		}
	}
}

// SignReceipt computes and attaches an HMAC-SHA256 signature over the canonical
// .dolf payload (excluding ReceiptSignature itself).
func (d *FlowDoc) SignReceipt(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("dolf receipt: signing secret cannot be empty")
	}
	sig, err := d.computeSignature(secret)
	if err != nil {
		return err
	}
	d.ReceiptSignature = "hmac-sha256:" + sig
	return nil
}

// VerifyReceipt validates ReceiptSignature against secret in constant time.
func (d *FlowDoc) VerifyReceipt(secret string) bool {
	if !strings.HasPrefix(d.ReceiptSignature, "hmac-sha256:") || strings.TrimSpace(secret) == "" {
		return false
	}
	provided := strings.TrimPrefix(d.ReceiptSignature, "hmac-sha256:")
	expected, err := d.computeSignature(secret)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(provided), []byte(expected))
}

func (d *FlowDoc) computeSignature(secret string) (string, error) {
	clone := *d
	clone.ReceiptSignature = ""
	canonical, err := json.Marshal(clone)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("dolfin-dolf-v1:"))
	mac.Write(canonical)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// FormatExpr renders an AST Expr concisely (used internally for error messages
// and compact query/filter mutation step labels).
func FormatExpr(expr Expr) string {
	switch e := expr.(type) {
	case *IdentExpr:
		return e.Name
	case *StringLit:
		return `"` + e.Value + `"`
	case *DecimalLit:
		return e.Raw
	case *BoolLit:
		if e.Value {
			return "true"
		}
		return "false"
	case *UnaryExpr:
		return string(e.Op) + FormatExpr(e.X)
	case *BinaryExpr:
		return FormatExpr(e.Left) + " " + string(e.Op) + " " + FormatExpr(e.Right)
	case *ChainExpr:
		var b strings.Builder
		b.WriteString(FormatExpr(e.Root))
		for _, step := range e.Steps {
			b.WriteByte('.')
			switch st := step.(type) {
			case *PropStep:
				b.WriteString(st.Name)
			case *CallStep:
				b.WriteString(st.Name)
				b.WriteByte('(')
				for i, arg := range st.Args {
					if i > 0 {
						b.WriteString(", ")
					}
					b.WriteString(FormatExpr(arg))
				}
				b.WriteByte(')')
			}
		}
		return b.String()
	default:
		return ""
	}
}

func isSensitiveBinding(name string) bool {
	lower := strings.ToLower(name)
	for _, kw := range []string{"password", "secret", "token", "session", "key", "hash"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
