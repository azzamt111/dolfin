package dol

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// RenderDolfViewerHTML generates a self-contained, zero-dependency, XSS-safe
// visual HTML viewer for a .dolf (DOL-Flow) provenance document & receipt.
func RenderDolfViewerHTML(doc *FlowDoc) string {
	if doc == nil {
		return "<!DOCTYPE html><html><body><p>Empty .dolf document</p></body></html>"
	}

	rawJSONBytes, _ := json.MarshalIndent(doc, "", "  ")
	rawJSONEscaped := html.EscapeString(string(rawJSONBytes))
	rawJSONForJS := strings.ReplaceAll(string(rawJSONBytes), "</", `<\/`)

	var hooksHTML strings.Builder
	for _, h := range doc.Hooks {
		edgeByTarget := make(map[string][]FlowEdge)
		for _, e := range h.Edges {
			edgeByTarget[e.To] = append(edgeByTarget[e.To], e)
		}

		hooksHTML.WriteString(`<section class="hook-section">`)
		hooksHTML.WriteString(`<div class="hook-header">`)
		hooksHTML.WriteString(fmt.Sprintf(`<span class="hook-pill hook-%s">%s</span>`, html.EscapeString(strings.ToLower(h.Hook)), html.EscapeString(h.Hook)))
		if h.FormID != "" {
			hooksHTML.WriteString(fmt.Sprintf(`<span class="meta-chip">form: %s</span>`, html.EscapeString(h.FormID)))
		}
		if len(h.ForwardTargets) > 0 {
			hooksHTML.WriteString(fmt.Sprintf(`<span class="meta-chip">forwards to: #%s</span>`, html.EscapeString(strings.Join(h.ForwardTargets, ", #"))))
		}
		hooksHTML.WriteString(fmt.Sprintf(`<span class="hook-counts">%d nodes &middot; %d edges</span>`, len(h.Nodes), len(h.Edges)))
		hooksHTML.WriteString(`</div>`)

		hooksHTML.WriteString(`<div class="dag-flow">`)
		for i, node := range h.Nodes {
			if i > 0 {
				incoming := edgeByTarget[node.ID]
				edgeLabels := make([]string, 0, len(incoming))
				for _, e := range incoming {
					edgeLabels = append(edgeLabels, fmt.Sprintf("%s → %s (%s)", e.From, e.To, e.Var))
				}
				labelText := "next step"
				if len(edgeLabels) > 0 {
					labelText = strings.Join(edgeLabels, " · ")
				}
				hooksHTML.WriteString(`<div class="dag-arrow">`)
				hooksHTML.WriteString(`<svg width="20" height="28" viewBox="0 0 20 28" aria-hidden="true"><line x1="10" y1="0" x2="10" y2="21" stroke="#38bdf8" stroke-width="2"/><polygon points="4,19 10,27 16,19" fill="#38bdf8"/></svg>`)
				hooksHTML.WriteString(fmt.Sprintf(`<span class="edge-label">%s</span>`, html.EscapeString(labelText)))
				hooksHTML.WriteString(`</div>`)
			}

			kindClass := kindCSSClass(node.Kind)
			hooksHTML.WriteString(fmt.Sprintf(`<article class="node-card node-%s">`, kindClass))
			hooksHTML.WriteString(`<div class="node-top">`)
			hooksHTML.WriteString(fmt.Sprintf(`<span class="node-id">%s</span>`, html.EscapeString(node.ID)))
			hooksHTML.WriteString(fmt.Sprintf(`<span class="kind-badge kind-%s">%s</span>`, kindClass, html.EscapeString(strings.ToUpper(node.Kind))))
			if node.Binding != "" {
				hooksHTML.WriteString(fmt.Sprintf(`<span class="binding-name">%s</span>`, html.EscapeString(node.Binding)))
			}
			if node.SourceTable != "" {
				srcLabel := node.SourceTable
				if node.SourceColumn != "" {
					srcLabel += "." + node.SourceColumn
				}
				hooksHTML.WriteString(fmt.Sprintf(`<span class="enbase-badge">enbase: %s</span>`, html.EscapeString(srcLabel)))
			}
			if node.Line > 0 {
				hooksHTML.WriteString(fmt.Sprintf(`<span class="line-num">L%d</span>`, node.Line))
			}
			hooksHTML.WriteString(`</div>`)

			hooksHTML.WriteString(fmt.Sprintf(`<code class="node-expr">%s</code>`, html.EscapeString(node.Expr)))

			if node.Redacted {
				hooksHTML.WriteString(`<div class="node-val-row"><span class="val-label">Value:</span> <span class="val-redacted">REDACTED</span></div>`)
			} else if node.Value != "" {
				hooksHTML.WriteString(fmt.Sprintf(`<div class="node-val-row"><span class="val-label">Value:</span> <span class="val-live">%s</span></div>`, html.EscapeString(node.Value)))
			}
			hooksHTML.WriteString(`</article>`)
		}
		hooksHTML.WriteString(`</div></section>`)
	}

	var auditRowsHTML strings.Builder
	if len(doc.AuditLog) == 0 {
		auditRowsHTML.WriteString(`<tr><td colspan="5" class="muted">No runtime audit events recorded yet (static compile-time provenance).</td></tr>`)
	} else {
		for _, ev := range doc.AuditLog {
			target := ev.Table
			if ev.Column != "" {
				if target != "" {
					target += "." + ev.Column
				} else {
					target = ev.Column
				}
			}
			msg := ev.Message
			if ev.FallbackValue != "" {
				msg = fmt.Sprintf("%s (fallback=%s)", msg, ev.FallbackValue)
			}
			auditRowsHTML.WriteString("<tr>")
			auditRowsHTML.WriteString(fmt.Sprintf(`<td class="mono">%s</td>`, html.EscapeString(ev.Timestamp)))
			auditRowsHTML.WriteString(fmt.Sprintf(`<td><span class="audit-pill">%s</span></td>`, html.EscapeString(ev.Action)))
			auditRowsHTML.WriteString(fmt.Sprintf(`<td class="mono">%s</td>`, html.EscapeString(ev.Scope)))
			auditRowsHTML.WriteString(fmt.Sprintf(`<td class="mono">%s</td>`, html.EscapeString(target)))
			auditRowsHTML.WriteString(fmt.Sprintf(`<td>%s</td>`, html.EscapeString(msg)))
			auditRowsHTML.WriteString("</tr>")
		}
	}

	sigText := "unsigned"
	sigClass := "sig-unsigned"
	if doc.ReceiptSignature != "" {
		sigText = doc.ReceiptSignature
		sigClass = "sig-signed"
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>DOL-Flow (.dolf) — #%s</title>
<style>
  :root {
    --bg: #0b1120;
    --panel: #111827;
    --card: #162033;
    --border: #263449;
    --text: #e2e8f0;
    --muted: #94a3b8;
    --accent: #38bdf8;
    --green: #34d399;
    --amber: #fbbf24;
    --purple: #c084fc;
    --red: #f87171;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    background: var(--bg);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    line-height: 1.5;
    padding: 20px;
  }
  .container { max-width: 920px; margin: 0 auto; }
  .header {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 18px 20px;
    margin-bottom: 18px;
  }
  .header-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  h1 { margin: 0; font-size: 20px; color: #f8fafc; }
  .element-tag { color: var(--accent); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .toolbar { display: flex; gap: 8px; }
  .btn {
    background: #1e293b;
    color: #e2e8f0;
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 6px 12px;
    font-size: 13px;
    cursor: pointer;
  }
  .btn:hover { background: #263449; }
  .btn-primary { background: #0284c7; border-color: #0369a1; color: #fff; }
  .btn-primary:hover { background: #0369a1; }
  .meta-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 18px;
    margin-top: 12px;
    font-size: 13px;
    color: var(--muted);
  }
  .mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .sig-bar {
    margin-top: 10px;
    padding: 8px 10px;
    border-radius: 8px;
    font-size: 12px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    word-break: break-all;
  }
  .sig-signed { background: rgba(52, 211, 153, 0.1); border: 1px solid rgba(52, 211, 153, 0.35); color: var(--green); }
  .sig-unsigned { background: rgba(251, 191, 36, 0.1); border: 1px solid rgba(251, 191, 36, 0.35); color: var(--amber); }
  .hook-section {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 16px 20px;
    margin-bottom: 18px;
  }
  .hook-header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-bottom: 16px;
  }
  .hook-pill {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-weight: 600;
    font-size: 13px;
    padding: 3px 10px;
    border-radius: 999px;
  }
  .hook-onrender { background: rgba(56, 189, 248, 0.16); color: var(--accent); border: 1px solid rgba(56, 189, 248, 0.35); }
  .hook-onclick { background: rgba(192, 132, 252, 0.16); color: var(--purple); border: 1px solid rgba(192, 132, 252, 0.35); }
  .meta-chip {
    font-size: 12px;
    background: #1e293b;
    color: #cbd5e1;
    padding: 2px 8px;
    border-radius: 6px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  }
  .hook-counts { margin-left: auto; font-size: 12px; color: var(--muted); }
  .dag-flow { display: flex; flex-direction: column; align-items: stretch; }
  .dag-arrow {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 2px 0 2px 24px;
  }
  .edge-label {
    font-size: 12px;
    color: var(--accent);
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    background: rgba(56, 189, 248, 0.1);
    padding: 2px 8px;
    border-radius: 999px;
  }
  .node-card {
    background: var(--card);
    border: 1px solid var(--border);
    border-left: 4px solid var(--accent);
    border-radius: 10px;
    padding: 12px 14px;
  }
  .node-source { border-left-color: var(--accent); }
  .node-query { border-left-color: var(--green); }
  .node-transform { border-left-color: var(--amber); }
  .node-action { border-left-color: var(--purple); }
  .node-sink { border-left-color: #22d3ee; }
  .node-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }
  .node-id { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-weight: 700; color: #f8fafc; font-size: 13px; }
  .kind-badge {
    font-size: 11px;
    font-weight: 700;
    padding: 2px 7px;
    border-radius: 5px;
    letter-spacing: 0.04em;
  }
  .kind-source { background: rgba(56, 189, 248, 0.15); color: var(--accent); }
  .kind-query { background: rgba(52, 211, 153, 0.15); color: var(--green); }
  .kind-transform { background: rgba(251, 191, 36, 0.15); color: var(--amber); }
  .kind-action { background: rgba(192, 132, 252, 0.15); color: var(--purple); }
  .kind-sink { background: rgba(34, 211, 238, 0.15); color: #22d3ee; }
  .binding-name { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px; color: #f1f5f9; font-weight: 600; }
  .enbase-badge {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12px;
    background: rgba(52, 211, 153, 0.14);
    color: var(--green);
    border: 1px solid rgba(52, 211, 153, 0.3);
    padding: 1px 8px;
    border-radius: 999px;
  }
  .line-num { margin-left: auto; font-size: 11px; color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .node-expr {
    display: block;
    background: #0b1120;
    border: 1px solid #1e293b;
    border-radius: 6px;
    padding: 8px 10px;
    font-size: 13px;
    color: #cbd5e1;
    overflow-x: auto;
  }
  .node-val-row { margin-top: 8px; font-size: 13px; display: flex; align-items: center; gap: 8px; }
  .val-label { color: var(--muted); }
  .val-live {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    background: rgba(34, 211, 238, 0.12);
    color: #67e8f9;
    padding: 2px 8px;
    border-radius: 6px;
    font-weight: 600;
  }
  .val-redacted {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    background: rgba(248, 113, 113, 0.14);
    color: var(--red);
    border: 1px solid rgba(248, 113, 113, 0.35);
    padding: 2px 8px;
    border-radius: 6px;
    font-size: 12px;
    font-weight: 600;
  }
  .audit-panel {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 16px 20px;
    margin-bottom: 18px;
  }
  .audit-panel h2 { margin: 0 0 12px 0; font-size: 15px; color: #f8fafc; }
  table { width: 100%%; border-collapse: collapse; font-size: 12px; }
  th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); font-weight: 600; }
  .audit-pill {
    background: #1e293b;
    color: #93c5fd;
    padding: 2px 7px;
    border-radius: 5px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-weight: 600;
  }
  .muted { color: var(--muted); }
  .raw-panel {
    display: none;
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 16px 20px;
  }
  .raw-panel pre {
    margin: 0;
    background: #0b1120;
    padding: 14px;
    border-radius: 8px;
    overflow: auto;
    font-size: 12px;
    color: #cbd5e1;
  }
</style>
</head>
<body>
<div class="container">
  <header class="header">
    <div class="header-top">
      <h1>DOL-Flow Audit <span class="element-tag">#%s</span></h1>
      <div class="toolbar">
        <button type="button" class="btn" id="toggleRawBtn">Raw .dolf JSON</button>
        <button type="button" class="btn btn-primary" id="downloadDolfBtn">Export .dolf</button>
      </div>
    </div>
    <div class="meta-grid">
      <span><strong>Format:</strong> <span class="mono">%s</span></span>
      <span><strong>Route:</strong> <span class="mono">%s</span></span>
      <span><strong>Source:</strong> <span class="mono">%s</span></span>
    </div>
    <div class="sig-bar %s"><strong>Receipt Signature:</strong> %s</div>
  </header>

  <div id="visualView">
    %s
    <section class="audit-panel">
      <h2>Audit Trail &#119964; (%d event(s))</h2>
      <table>
        <thead>
          <tr><th>Timestamp</th><th>Action</th><th>Scope</th><th>Target</th><th>Message</th></tr>
        </thead>
        <tbody>%s</tbody>
      </table>
    </section>
  </div>

  <section class="raw-panel" id="rawView">
    <pre>%s</pre>
  </section>
</div>
<script>
(function () {
  var docData = %s;
  var toggleBtn = document.getElementById('toggleRawBtn');
  var visualView = document.getElementById('visualView');
  var rawView = document.getElementById('rawView');
  var showingRaw = false;
  toggleBtn.addEventListener('click', function () {
    showingRaw = !showingRaw;
    visualView.style.display = showingRaw ? 'none' : 'block';
    rawView.style.display = showingRaw ? 'block' : 'none';
    toggleBtn.textContent = showingRaw ? 'Visual Flow' : 'Raw .dolf JSON';
  });
  document.getElementById('downloadDolfBtn').addEventListener('click', function () {
    var blob = new Blob([JSON.stringify(docData, null, 2)], { type: 'application/json' });
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = (docData.elementId || 'cell') + '.dolf';
    a.click();
    URL.revokeObjectURL(url);
  });
})();
</script>
</body>
</html>
`,
		html.EscapeString(doc.ElementID),
		html.EscapeString(doc.ElementID),
		html.EscapeString(doc.Format),
		html.EscapeString(doc.Route),
		html.EscapeString(doc.SourceFile),
		sigClass,
		html.EscapeString(sigText),
		hooksHTML.String(),
		len(doc.AuditLog),
		auditRowsHTML.String(),
		rawJSONEscaped,
		rawJSONForJS,
	)
}

func kindCSSClass(kind string) string {
	switch strings.ToLower(kind) {
	case "source", "query", "transform", "action", "sink":
		return strings.ToLower(kind)
	default:
		return "transform"
	}
}
