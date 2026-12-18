package element

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ClickBinding connects a button element (and optional form flag) in index.html
// to its compiled Go backend onClick endpoint.
type ClickBinding struct {
	ButtonID string `json:"buttonId"`
	FormID   string `json:"formId,omitempty"`
	Endpoint string `json:"endpoint"`
}

// ActionResponse is the JSON payload returned by a compiled onClick handler
// to update target elements via .forwardToElement("<id>") or trigger a redirect.
type ActionResponse struct {
	Updates  map[string]string `json:"updates,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
}

type actionRequestPayload struct {
	Fields map[string]string `json:"fields"`
}

// ActionContext is the execution context for button onClick(() { ... }); handlers.
// It intentionally does NOT expose Render() because onClick executes backend
// actions and uses ForwardToElement(targetID, value) to update target fields.
type ActionContext struct {
	formID        string
	allowedFields map[string]bool
	fields        map[string]string
	updates       map[string]string
	redirect      string
}

// NewActionContext parses form-flagged field values from r (JSON or form-encoded)
// and restricts Value(fieldID) strictly to allowedFields.
func NewActionContext(r *http.Request, formID string, allowedFields []string) (*ActionContext, error) {
	allowed := make(map[string]bool, len(allowedFields))
	for _, f := range allowedFields {
		allowed[f] = true
	}

	ctx := &ActionContext{
		formID:        formID,
		allowedFields: allowed,
		fields:        make(map[string]string),
		updates:       make(map[string]string),
	}

	if r == nil || r.Body == nil {
		return ctx, nil
	}

	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(contentType, "application/json") {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			return nil, fmt.Errorf("element action: failed reading JSON body: %w", err)
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			var payload actionRequestPayload
			if err := json.Unmarshal(raw, &payload); err != nil {
				return nil, fmt.Errorf("element action: invalid JSON payload: %w", err)
			}
			for k, v := range payload.Fields {
				ctx.fields[k] = v
			}
		}
		return ctx, nil
	}

	if strings.Contains(contentType, "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			return nil, fmt.Errorf("element action: failed parsing form body: %w", err)
		}
		for k := range r.PostForm {
			ctx.fields[k] = r.PostForm.Get(k)
		}
	}

	return ctx, nil
}

// Value realizes `element.get("<field_id>").value()` inside a form-flagged onClick.
func (c *ActionContext) Value(fieldID string) (string, error) {
	if c.formID == "" {
		return "", fmt.Errorf("element action: cannot read .value() from %q without .form(\"<form_id>\")", fieldID)
	}
	if !c.allowedFields[fieldID] {
		return "", fmt.Errorf("element action: field %q is not bound to form %q", fieldID, c.formID)
	}
	return c.fields[fieldID], nil
}

// ForwardToElement realizes `.forwardToElement("<target_id>")` by queuing a
// live DOM update for targetID without reloading the page.
func (c *ActionContext) ForwardToElement(targetID, value string) {
	c.updates[targetID] = value
}

// SetRedirect records a route redirect requested by `md.redirect("<route>")`.
func (c *ActionContext) SetRedirect(route string) {
	c.redirect = route
}

// Updates returns a defensive copy of queued .forwardToElement patches.
func (c *ActionContext) Updates() map[string]string {
	out := make(map[string]string, len(c.updates))
	for k, v := range c.updates {
		out[k] = v
	}
	return out
}

// Redirect returns any redirect target set during onClick execution.
func (c *ActionContext) Redirect() string {
	return c.redirect
}

// WriteResponse serializes queued element updates and/or redirect as JSON.
func (c *ActionContext) WriteResponse(w http.ResponseWriter) error {
	if w == nil {
		return errors.New("element action: nil http.ResponseWriter")
	}
	resp := ActionResponse{
		Updates:  c.updates,
		Redirect: c.redirect,
	}
	w.Header().Set("Content-Type", "application/json")
	if c.redirect != "" {
		w.Header().Set("X-Dolfin-Redirect", c.redirect)
	}
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(resp)
}
