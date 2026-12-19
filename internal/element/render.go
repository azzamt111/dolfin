package element

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// RenderPatch holds the rendered display state produced by an element's onRender cell.
type RenderPatch struct {
	Text    string
	HasText bool
	Style   string
}

// RenderContext collects outputs from onRender(() { ... }); cells during page
// load / reload. It is safe for concurrent writes from parallel DAG branches.
type RenderContext struct {
	mu      sync.RWMutex
	patches map[string]RenderPatch
}

// NewRenderContext creates an empty RenderContext for a single page render.
func NewRenderContext() *RenderContext {
	return &RenderContext{
		patches: make(map[string]RenderPatch),
	}
}

// Render records the final `.render()` text output for elementID.
func (c *RenderContext) Render(elementID, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.patches[elementID]
	p.Text = value
	p.HasText = true
	c.patches[elementID] = p
}

// SetStyle records an optional inline style attribute for elementID during onRender
// (e.g., button color or display state).
func (c *RenderContext) SetStyle(elementID, style string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.patches[elementID]
	p.Style = style
	c.patches[elementID] = p
}

// Snapshot returns a defensive copy of all collected render patches.
func (c *RenderContext) Snapshot() map[string]RenderPatch {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]RenderPatch, len(c.patches))
	for k, v := range c.patches {
		out[k] = v
	}
	return out
}

type byteReplacement struct {
	start int
	end   int
	text  string
}

var attrPlaceholderRe = regexp.MustCompile(`(?i)\bplaceholder\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
var attrStyleRe = regexp.MustCompile(`(?i)\bstyle\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
var attrAuditRe = regexp.MustCompile(`(?i)\bdata-dol-audit\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)

// RenderHTML injects HTML-escaped onRender values from ctx into rawHTML and,
// when clickBindings are present, injects DOL-Fin's minimal client click bridge
// before </body>.
func RenderHTML(rawHTML string, ctx *RenderContext, clickBindings []ClickBinding) (string, error) {
	return RenderHTMLWithConfig(rawHTML, ctx, BridgeConfig{Clicks: clickBindings})
}

// RenderHTMLWithConfig injects HTML-escaped onRender values, annotates every
// audited element with data-dol-audit="<endpoint>", and injects the DOL-Fin
// client click + right-click [Audit] bridge before </body>.
func RenderHTMLWithConfig(rawHTML string, ctx *RenderContext, cfg BridgeConfig) (string, error) {
	idx, err := ParsePageIndex(rawHTML)
	if err != nil {
		return "", err
	}

	var patches map[string]RenderPatch
	if ctx != nil {
		patches = ctx.Snapshot()
	}

	auditByID := make(map[string]string, len(cfg.Audits))
	for _, a := range cfg.Audits {
		auditByID[a.ElementID] = a.Endpoint
	}

	// Collect all unique element IDs touched by either RenderContext or AuditBindings.
	touched := make(map[string]bool, len(patches)+len(auditByID))
	for id := range patches {
		touched[id] = true
	}
	for id := range auditByID {
		touched[id] = true
	}

	var edits []byteReplacement
	for id := range touched {
		info, ok := idx.Elements[id]
		if !ok {
			return "", fmt.Errorf("element render: id %q not found in index.html", id)
		}

		patch := patches[id]
		auditEndpoint := auditByID[id]

		openTag := rawHTML[info.StartOffset:info.OpenTagEnd]
		updatedOpenTag := openTag

		if patch.Style != "" {
			updatedOpenTag = upsertHTMLAttr(updatedOpenTag, attrStyleRe, "style", html.EscapeString(patch.Style))
		}
		if auditEndpoint != "" {
			updatedOpenTag = upsertHTMLAttr(updatedOpenTag, attrAuditRe, "data-dol-audit", html.EscapeString(auditEndpoint))
		}

		if info.IsVoid && info.Tag == "input" {
			if patch.HasText {
				updatedOpenTag = upsertHTMLAttr(updatedOpenTag, attrPlaceholderRe, "placeholder", html.EscapeString(patch.Text))
			}
			if updatedOpenTag != openTag {
				edits = append(edits, byteReplacement{
					start: info.StartOffset,
					end:   info.OpenTagEnd,
					text:  updatedOpenTag,
				})
			}
			continue
		}

		if !info.IsVoid && patch.HasText {
			edits = append(edits, byteReplacement{
				start: info.StartOffset,
				end:   info.CloseTagStart,
				text:  updatedOpenTag + html.EscapeString(patch.Text),
			})
		} else if updatedOpenTag != openTag {
			edits = append(edits, byteReplacement{
				start: info.StartOffset,
				end:   info.OpenTagEnd,
				text:  updatedOpenTag,
			})
		}
	}

	// Apply edits in descending offset order so earlier indices stay valid.
	sort.Slice(edits, func(i, j int) bool {
		return edits[i].start > edits[j].start
	})

	rendered := rawHTML
	for _, e := range edits {
		rendered = rendered[:e.start] + e.text + rendered[e.end:]
	}

	if len(cfg.Clicks) > 0 || len(cfg.Audits) > 0 {
		script := ClientBridgeScriptWithConfig(cfg)
		bodyClose := strings.LastIndex(strings.ToLower(rendered), "</body>")
		if bodyClose >= 0 {
			rendered = rendered[:bodyClose] + script + "\n" + rendered[bodyClose:]
		} else {
			rendered += "\n" + script
		}
	}

	return rendered, nil
}

func upsertHTMLAttr(openTag string, attrRe *regexp.Regexp, attrName, escapedVal string) string {
	replacement := fmt.Sprintf(`%s="%s"`, attrName, escapedVal)
	if attrRe.MatchString(openTag) {
		return attrRe.ReplaceAllString(openTag, replacement)
	}
	if strings.HasSuffix(openTag, "/>") {
		return strings.TrimRight(openTag[:len(openTag)-2], " ") + " " + replacement + " />"
	}
	return openTag[:len(openTag)-1] + " " + replacement + ">"
}
