package element

import (
	"encoding/json"
	"strings"
)

// ClientBridgeScript generates the minimal, self-contained client runtime script
// injected into compiled HTML pages that contain onClick buttons. It gathers
// form="<formId>" fields, POSTs with X-Dolfin-Action: 1, and applies returned
// .forwardToElement patches safely via textContent (never innerHTML) or navigates
// on redirect.
func ClientBridgeScript(bindings []ClickBinding) string {
	if len(bindings) == 0 {
		return ""
	}
	rawJSON, _ := json.Marshal(bindings)
	// Prevent accidental </script> termination inside inline script tags.
	safeJSON := strings.ReplaceAll(string(rawJSON), "</", `<\/`)

	return `<script data-dolfin-bridge>
(function () {
  var bindings = ` + safeJSON + `;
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
  bindings.forEach(function (b) {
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
})();
</script>`
}
