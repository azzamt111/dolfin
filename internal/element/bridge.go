package element

import (
	"encoding/json"
	"strings"
)

// AuditBinding connects an HTML element to its built-in .dolf audit endpoint
// (`/_dolfin/audit/<route>/<element_id>`) surfaced via the right-click [Audit] menu.
type AuditBinding struct {
	ElementID string `json:"elementId"`
	Endpoint  string `json:"endpoint"`
}

// BridgeConfig bundles both interactive onClick bindings and right-click [Audit] bindings.
type BridgeConfig struct {
	Clicks []ClickBinding `json:"clicks,omitempty"`
	Audits []AuditBinding `json:"audits,omitempty"`
}

// ClientBridgeScript generates the minimal client runtime script for onClick bindings.
func ClientBridgeScript(bindings []ClickBinding) string {
	return ClientBridgeScriptWithConfig(BridgeConfig{Clicks: bindings})
}

// ClientBridgeScriptWithConfig generates the self-contained DOL-Fin client script
// handling onClick button actions, form="<id>" collection, XSS-safe DOM updates,
// and the built-in right-click [Audit] context menu + .dolf DOL-Flow inspector.
func ClientBridgeScriptWithConfig(cfg BridgeConfig) string {
	if len(cfg.Clicks) == 0 && len(cfg.Audits) == 0 {
		return ""
	}
	rawJSON, _ := json.Marshal(cfg)
	// Prevent accidental </script> termination inside inline script tags.
	safeJSON := strings.ReplaceAll(string(rawJSON), "</", `<\/`)

	return `<script data-dolfin-bridge>
(function () {
  var cfg = ` + safeJSON + `;
  var clicks = cfg.clicks || [];
  var audits = cfg.audits || [];

  function collectFormFields(formId) {
    var fields = {};
    if (!formId) return fields;
    var nodes = document.querySelectorAll('[form="' + formId + '"], #' + formId + ' input, #' + formId + ' textarea, #' + formId + ' select');
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      if (!el.id) continue;
      if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') {
        fields[el.id] = el.value || '';
      }
    }
    return fields;
  }

  clicks.forEach(function (b) {
    var btn = document.getElementById(b.buttonId);
    if (!btn) return;
    btn.addEventListener('click', function (ev) {
      ev.preventDefault();
      var payload = { fields: collectFormFields(b.formId) };
      fetch(b.endpoint, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Dolfin-Action': '1' },
        body: JSON.stringify(payload)
      })
        .then(function (res) { return res.json(); })
        .then(function (data) {
          if (data && data.updates) {
            Object.keys(data.updates).forEach(function (targetId) {
              var target = document.getElementById(targetId);
              if (target) target.textContent = data.updates[targetId];
            });
          }
          if (data && data.redirect) {
            window.location.assign(data.redirect);
          }
        });
    });
  });

  if (audits.length > 0) {
    var menu = document.createElement('div');
    menu.setAttribute('data-dolfin-audit-menu', '1');
    menu.style.cssText = 'position:fixed;display:none;z-index:99999;background:#111827;color:#f9fafb;border:1px solid #374151;border-radius:6px;padding:4px;box-shadow:0 8px 24px rgba(0,0,0,0.35);font-family:monospace;font-size:13px;';
    var auditBtn = document.createElement('button');
    auditBtn.type = 'button';
    auditBtn.textContent = '[Audit]';
    auditBtn.style.cssText = 'background:transparent;color:#38bdf8;border:none;padding:6px 12px;cursor:pointer;font-family:inherit;font-size:13px;';
    menu.appendChild(auditBtn);
    document.body.appendChild(menu);

    var activeEndpoint = '';
    var activeElementId = '';

    function hideMenu() {
      menu.style.display = 'none';
    }

    function showFlowModal(doc) {
      var existing = document.getElementById('dolfin-audit-modal');
      if (existing) existing.remove();

      var overlay = document.createElement('div');
      overlay.id = 'dolfin-audit-modal';
      overlay.style.cssText = 'position:fixed;inset:0;background:rgba(0,0,0,0.6);z-index:100000;display:flex;align-items:center;justify-content:center;padding:24px;';

      var panel = document.createElement('div');
      panel.style.cssText = 'background:#0f172a;color:#e2e8f0;border:1px solid #334155;border-radius:10px;max-width:760px;width:100%;max-height:80vh;overflow:auto;padding:20px;font-family:monospace;font-size:13px;';

      var title = document.createElement('h3');
      title.textContent = 'DOL-Flow Audit (.dolf) — #' + (doc.elementId || activeElementId);
      title.style.cssText = 'margin:0 0 8px 0;color:#38bdf8;';
      panel.appendChild(title);

      var meta = document.createElement('div');
      meta.textContent = 'Route: ' + (doc.route || '') + ' | Source: ' + (doc.sourceFile || '') + (doc.receiptSignature ? ' | Sig: ' + doc.receiptSignature : '');
      meta.style.cssText = 'margin-bottom:12px;color:#94a3b8;font-size:12px;word-break:break-all;';
      panel.appendChild(meta);

      var pre = document.createElement('pre');
      pre.textContent = JSON.stringify(doc, null, 2);
      pre.style.cssText = 'background:#020617;padding:12px;border-radius:6px;overflow:auto;white-space:pre-wrap;';
      panel.appendChild(pre);

      var actions = document.createElement('div');
      actions.style.cssText = 'margin-top:12px;display:flex;gap:8px;justify-content:flex-end;';

      var dlBtn = document.createElement('button');
      dlBtn.type = 'button';
      dlBtn.textContent = 'Export .dolf';
      dlBtn.style.cssText = 'background:#0284c7;color:#fff;border:none;border-radius:6px;padding:6px 12px;cursor:pointer;';
      dlBtn.addEventListener('click', function () {
        var blob = new Blob([JSON.stringify(doc, null, 2)], { type: 'application/json' });
        var url = URL.createObjectURL(blob);
        var a = document.createElement('a');
        a.href = url;
        a.download = (doc.elementId || 'cell') + '.dolf';
        a.click();
        URL.revokeObjectURL(url);
      });

      var closeBtn = document.createElement('button');
      closeBtn.type = 'button';
      closeBtn.textContent = 'Close';
      closeBtn.style.cssText = 'background:#334155;color:#fff;border:none;border-radius:6px;padding:6px 12px;cursor:pointer;';
      closeBtn.addEventListener('click', function () { overlay.remove(); });

      actions.appendChild(dlBtn);
      actions.appendChild(closeBtn);
      panel.appendChild(actions);
      overlay.appendChild(panel);
      overlay.addEventListener('click', function (ev) { if (ev.target === overlay) overlay.remove(); });
      document.body.appendChild(overlay);
    }

    auditBtn.addEventListener('click', function () {
      hideMenu();
      if (!activeEndpoint) return;
      fetch(activeEndpoint, { headers: { 'X-Dolfin-Audit': '1' } })
        .then(function (res) { return res.json(); })
        .then(function (doc) { showFlowModal(doc); });
    });

    document.addEventListener('click', hideMenu);
    document.addEventListener('contextmenu', function (ev) {
      var target = ev.target && ev.target.closest ? ev.target.closest('[data-dol-audit]') : null;
      if (!target) {
        hideMenu();
        return;
      }
      ev.preventDefault();
      activeEndpoint = target.getAttribute('data-dol-audit') || '';
      activeElementId = target.id || '';
      menu.style.left = ev.clientX + 'px';
      menu.style.top = ev.clientY + 'px';
      menu.style.display = 'block';
    });
  }
})();
</script>`
}
