package dol

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// RenderDolfViewerHTML generates a self-contained, zero-dependency, XSS-safe
// 100% graphical horizontal SVG viewer rendered directly from .dolf mutation
// nodes and edges (no script parsing).
func RenderDolfViewerHTML(doc *FlowDoc) string {
	if doc == nil {
		return "<!DOCTYPE html><html><body><p>Empty .dolf document</p></body></html>"
	}

	rawJSONBytes, _ := json.MarshalIndent(doc, "", "  ")
	rawJSONEscaped := html.EscapeString(string(rawJSONBytes))
	rawJSONForJS := strings.ReplaceAll(string(rawJSONBytes), "</", `<\/`)

	var metaSummary strings.Builder
	for _, h := range doc.Hooks {
		for _, n := range h.Nodes {
			if n.SourceTable != "" {
				src := n.SourceTable
				if n.SourceColumn != "" {
					src += "." + n.SourceColumn
				}
				metaSummary.WriteString(fmt.Sprintf(`<span class="chip chip-green">enbase: %s</span>`, html.EscapeString(src)))
			}
		}
	}

	sigText := "unsigned"
	sigClass := "sig-unsigned"
	if doc.ReceiptSignature != "" {
		sigText = doc.ReceiptSignature
		sigClass = "sig-signed"
	}

	var auditRowsHTML strings.Builder
	if len(doc.AuditLog) == 0 {
		auditRowsHTML.WriteString(`<tr><td colspan="5" class="muted">No runtime audit events recorded yet.</td></tr>`)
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
    --canvas: #070d1a;
    --border: #243247;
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
    padding: 20px;
  }
  .wrap { max-width: 1160px; margin: 0 auto; }
  .bar {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 14px 18px;
    margin-bottom: 16px;
  }
  .bar-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
  }
  h1 { margin: 0; font-size: 18px; color: #f8fafc; }
  .el-id { color: var(--accent); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .btns { display: flex; gap: 8px; }
  .btn {
    background: #1e293b;
    color: #e2e8f0;
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 6px 12px;
    font-size: 12px;
    cursor: pointer;
  }
  .btn-primary { background: #0284c7; border-color: #0369a1; color: #fff; }
  .meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 14px;
    margin-top: 10px;
    font-size: 12px;
    color: var(--muted);
  }
  .mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .chip {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12px;
    padding: 2px 8px;
    border-radius: 999px;
    background: #1e293b;
    color: #cbd5e1;
  }
  .chip-green {
    background: rgba(52, 211, 153, 0.14);
    color: var(--green);
    border: 1px solid rgba(52, 211, 153, 0.35);
  }
  .sig {
    margin-top: 10px;
    padding: 7px 10px;
    border-radius: 8px;
    font-size: 12px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    word-break: break-all;
  }
  .sig-signed { background: rgba(52, 211, 153, 0.1); border: 1px solid rgba(52, 211, 153, 0.3); color: var(--green); }
  .sig-unsigned { background: rgba(251, 191, 36, 0.1); border: 1px solid rgba(251, 191, 36, 0.3); color: var(--amber); }
  .hook-box {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 14px 16px;
    margin-bottom: 16px;
  }
  .hook-title {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 12px;
    font-size: 13px;
  }
  .hook-pill {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-weight: 700;
    font-size: 12px;
    padding: 3px 10px;
    border-radius: 999px;
    background: rgba(56, 189, 248, 0.14);
    color: var(--accent);
    border: 1px solid rgba(56, 189, 248, 0.35);
  }
  .hook-pill.onclick {
    background: rgba(192, 132, 252, 0.14);
    color: var(--purple);
    border-color: rgba(192, 132, 252, 0.35);
  }
  .svg-scroll {
    background: var(--canvas);
    border: 1px solid #1a263a;
    border-radius: 10px;
    overflow-x: auto;
    padding: 14px;
  }
  .audit-box {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 14px 16px;
  }
  .audit-box h2 { margin: 0 0 10px 0; font-size: 14px; color: #f8fafc; }
  table { width: 100%%; border-collapse: collapse; font-size: 12px; }
  th, td { text-align: left; padding: 7px 9px; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); }
  .audit-pill {
    background: #1e293b;
    color: #93c5fd;
    padding: 2px 7px;
    border-radius: 5px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-weight: 600;
  }
  .muted { color: var(--muted); }
  .raw-box {
    display: none;
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 14px 16px;
  }
  .raw-box pre {
    margin: 0;
    background: var(--canvas);
    padding: 14px;
    border-radius: 8px;
    overflow: auto;
    font-size: 12px;
    color: #cbd5e1;
  }
</style>
</head>
<body>
<div class="wrap">
  <header class="bar">
    <div class="bar-top">
      <h1>DOL-Flow (.dolf) <span class="el-id">#%s</span></h1>
      <div class="btns">
        <button type="button" class="btn" id="toggleRawBtn">Raw .dolf JSON</button>
        <button type="button" class="btn btn-primary" id="downloadBtn">Export .dolf</button>
      </div>
    </div>
    <div class="meta">
      <span>Route: <strong class="mono">%s</strong></span>
      <span>Source: <strong class="mono">%s</strong></span>
      %s
    </div>
    <div class="sig %s"><strong>Receipt:</strong> %s</div>
  </header>

  <div id="visualView">
    <div id="flowRoot"></div>
    <section class="audit-box">
      <h2>Audit Trail &#119964; (%d event(s))</h2>
      <div style="overflow-x:auto">
        <table>
          <thead><tr><th>Timestamp</th><th>Action</th><th>Scope</th><th>Target</th><th>Message</th></tr></thead>
          <tbody>%s</tbody>
        </table>
      </div>
    </section>
  </div>

  <section class="raw-box" id="rawView">
    <pre>%s</pre>
  </section>
</div>
<script>
(function () {
  var doc = %s;
  var NS = 'http://www.w3.org/2000/svg';

  function svgEl(tag, attrs, text) {
    var el = document.createElementNS(NS, tag);
    if (attrs) Object.keys(attrs).forEach(function (k) { el.setAttribute(k, attrs[k]); });
    if (text !== undefined) el.textContent = text;
    return el;
  }

  function boxWidth(node) {
    var valText = node.redacted ? 'REDACTED' : (node.value || '');
    var subText = (node.role === 'sink' && node.target) ? node.target : '';
    var base = Math.max((node.op || '').length, valText.length, subText.length);
    return Math.max(76, Math.min(390, base * 7.8 + 30));
  }

  var PALETTE = {
    module:    { fill: '#0f253d', stroke: '#38bdf8', text: '#e0f2fe' },
    binding:   { fill: '#172554', stroke: '#60a5fa', text: '#dbeafe' },
    op:        { fill: '#1e1b4b', stroke: '#a78bfa', text: '#ede9fe' },
    query:     { fill: '#064e3b', stroke: '#34d399', text: '#d1fae5' },
    transform: { fill: '#451a03', stroke: '#fbbf24', text: '#fef3c7' },
    action:    { fill: '#3b0764', stroke: '#c084fc', text: '#f3e8ff' },
    sink:      { fill: '#083344', stroke: '#22d3ee', text: '#cffafe' }
  };

  // Pure graph layout directly from .dolf nodes + edges (zero script parsing).
  function renderHookSVG(hook) {
    var nodes = hook.nodes || [];
    var edges = hook.edges || [];
    var byId = {};
    nodes.forEach(function (n) { byId[n.id] = n; });

    var flowNext = {};
    var hasFlowIn = {};
    var inputEdges = [];

    edges.forEach(function (e) {
      if (e.kind === 'input') {
        inputEdges.push(e);
      } else {
        if (!flowNext[e.from]) {
          flowNext[e.from] = e.to;
          hasFlowIn[e.to] = true;
        } else {
          inputEdges.push(e);
        }
      }
    });

    // Build horizontal lanes by following flowNext chains from roots.
    var visited = {};
    var lanes = [];
    nodes.forEach(function (n) {
      if (hasFlowIn[n.id] || visited[n.id]) return;
      var lane = [];
      var cur = n.id;
      while (cur && byId[cur] && !visited[cur]) {
        visited[cur] = true;
        lane.push(byId[cur]);
        cur = flowNext[cur];
      }
      if (lane.length > 0) lanes.push(lane);
    });
    nodes.forEach(function (n) {
      if (!visited[n.id]) {
        visited[n.id] = true;
        lanes.push([n]);
      }
    });

    var gapX = 44;
    var laneGapY = 96;
    var startX = 20;
    var startY = 26;
    var boxH = 44;

    var layoutById = {};
    var laneItems = lanes.map(function (lane, laneIdx) {
      var x = startX;
      var y = startY + laneIdx * laneGapY;
      return lane.map(function (n) {
        var w = boxWidth(n);
        var it = { node: n, lane: laneIdx, x: x, y: y, w: w, h: boxH };
        layoutById[n.id] = it;
        x += w + gapX;
        return it;
      });
    });

    // Shift downstream consumers right of upstream input bindings so drop-in arrows stay strictly left-to-right.
    for (var pass = 0; pass < 3; pass++) {
      inputEdges.forEach(function (e) {
        var s = layoutById[e.from];
        var t = layoutById[e.to];
        if (!s || !t || s.lane === t.lane) return;
        var neededX = s.x + s.w + 26;
        if (t.x < neededX) {
          var shift = neededX - t.x;
          var arr = laneItems[t.lane];
          var moving = false;
          for (var i = 0; i < arr.length; i++) {
            if (arr[i].node.id === t.node.id) moving = true;
            if (moving) arr[i].x += shift;
          }
        }
      });
    }

    var maxX = 480;
    laneItems.forEach(function (arr) {
      arr.forEach(function (it) {
        if (it.x + it.w + 30 > maxX) maxX = it.x + it.w + 30;
      });
    });
    var totalH = Math.max(110, startY + laneItems.length * laneGapY + 12);

    var svg = svgEl('svg', { width: maxX, height: totalH, viewBox: '0 0 ' + maxX + ' ' + totalH });
    var defs = svgEl('defs');
    var mFlow = svgEl('marker', { id: 'arrowFlow', viewBox: '0 0 10 10', refX: '9', refY: '5', markerWidth: '7', markerHeight: '7', orient: 'auto-start-reverse' });
    mFlow.appendChild(svgEl('path', { d: 'M 0 1 L 10 5 L 0 9 z', fill: '#38bdf8' }));
    defs.appendChild(mFlow);
    var mIn = svgEl('marker', { id: 'arrowIn', viewBox: '0 0 10 10', refX: '9', refY: '5', markerWidth: '7', markerHeight: '7', orient: 'auto-start-reverse' });
    mIn.appendChild(svgEl('path', { d: 'M 0 1 L 10 5 L 0 9 z', fill: '#60a5fa' }));
    defs.appendChild(mIn);
    svg.appendChild(defs);

    // 1. Horizontal same-lane arrows
    laneItems.forEach(function (arr) {
      for (var i = 0; i < arr.length - 1; i++) {
        var a = arr[i], b = arr[i + 1];
        var yMid = a.y + a.h / 2;
        svg.appendChild(svgEl('line', {
          x1: a.x + a.w,
          y1: yMid,
          x2: b.x - 2,
          y2: yMid,
          stroke: '#38bdf8',
          'stroke-width': '2',
          'marker-end': 'url(#arrowFlow)'
        }));
      }
    });

    // 2. Orthogonal cross-lane variable drop-in arrows
    var targetDropCount = {};
    inputEdges.forEach(function (e) {
      var s = layoutById[e.from];
      var t = layoutById[e.to];
      if (!s || !t) return;
      var idx = targetDropCount[t.node.id] || 0;
      targetDropCount[t.node.id] = idx + 1;

      var xStart = s.x + s.w;
      var yStart = s.y + s.h / 2;
      var xTurn = t.x + Math.min(t.w / 2, 28 + idx * 24);
      var yEnd = (s.y < t.y) ? (t.y - 2) : (t.y + t.h + 2);
      var d = 'M ' + xStart + ' ' + yStart + ' L ' + xTurn + ' ' + yStart + ' L ' + xTurn + ' ' + yEnd;
      svg.appendChild(svgEl('path', {
        d: d,
        fill: 'none',
        stroke: '#60a5fa',
        'stroke-width': '2',
        'stroke-dasharray': '5 3',
        'marker-end': 'url(#arrowIn)'
      }));
    });

    // 3. Draw graphical boxes + labels + live values
    laneItems.forEach(function (arr) {
      arr.forEach(function (it) {
        var n = it.node;
        var pal = PALETTE[n.role] || PALETTE.op;
        var sub = (n.role === 'sink' && n.target && n.op !== n.target) ? n.target : '';
        var val = n.redacted ? 'REDACTED' : (n.value || '');

        var g = svgEl('g');
        g.appendChild(svgEl('rect', {
          x: it.x,
          y: it.y,
          width: it.w,
          height: it.h,
          rx: n.role === 'binding' ? '22' : '8',
          fill: pal.fill,
          stroke: pal.stroke,
          'stroke-width': '1.8'
        }));
        g.appendChild(svgEl('text', {
          x: it.x + it.w / 2,
          y: it.y + (sub ? 19 : 27),
          'text-anchor': 'middle',
          fill: pal.text,
          'font-family': 'ui-monospace, SFMono-Regular, Menlo, monospace',
          'font-size': '12.5',
          'font-weight': '600'
        }, n.op));
        if (sub) {
          g.appendChild(svgEl('text', {
            x: it.x + it.w / 2,
            y: it.y + 35,
            'text-anchor': 'middle',
            fill: '#94a3b8',
            'font-family': 'ui-monospace, SFMono-Regular, Menlo, monospace',
            'font-size': '12'
          }, sub));
        }
        if (val) {
          g.appendChild(svgEl('text', {
            x: it.x + it.w / 2,
            y: it.y + it.h + 16,
            'text-anchor': 'middle',
            fill: n.redacted ? '#f87171' : '#34d399',
            'font-family': 'ui-monospace, SFMono-Regular, Menlo, monospace',
            'font-size': '12',
            'font-weight': '600'
          }, val));
        }
        svg.appendChild(g);
      });
    });

    return svg;
  }

  var flowRoot = document.getElementById('flowRoot');
  (doc.hooks || []).forEach(function (hook) {
    var box = document.createElement('section');
    box.className = 'hook-box';

    var title = document.createElement('div');
    title.className = 'hook-title';
    var pill = document.createElement('span');
    pill.className = 'hook-pill ' + (hook.hook === 'onClick' ? 'onclick' : '');
    pill.textContent = hook.hook;
    title.appendChild(pill);
    if (hook.formId) {
      var fc = document.createElement('span');
      fc.className = 'chip';
      fc.textContent = 'form: ' + hook.formId;
      title.appendChild(fc);
    }
    box.appendChild(title);

    var scroll = document.createElement('div');
    scroll.className = 'svg-scroll';
    scroll.appendChild(renderHookSVG(hook));
    box.appendChild(scroll);
    flowRoot.appendChild(box);
  });

  var toggleBtn = document.getElementById('toggleRawBtn');
  var visualView = document.getElementById('visualView');
  var rawView = document.getElementById('rawView');
  var showingRaw = false;
  toggleBtn.addEventListener('click', function () {
    showingRaw = !showingRaw;
    visualView.style.display = showingRaw ? 'none' : 'block';
    rawView.style.display = showingRaw ? 'block' : 'none';
    toggleBtn.textContent = showingRaw ? 'Graphical Flow' : 'Raw .dolf JSON';
  });

  document.getElementById('downloadBtn').addEventListener('click', function () {
    var blob = new Blob([JSON.stringify(doc, null, 2)], { type: 'application/json' });
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = (doc.elementId || 'cell') + '.dolf';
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
		html.EscapeString(doc.Route),
		html.EscapeString(doc.SourceFile),
		metaSummary.String(),
		sigClass,
		html.EscapeString(sigText),
		len(doc.AuditLog),
		auditRowsHTML.String(),
		rawJSONEscaped,
		rawJSONForJS,
	)
}
