package element

import (
	"fmt"
	"strings"
)

// ElementInfo records the compile-time metadata and byte spans of an HTML element
// carrying an id="..." attribute inside a page's index.html.
type ElementInfo struct {
	ID            string
	Tag           string // lower-cased tag name (e.g., "span", "input", "button")
	Type          string // lower-cased type attribute if present (e.g., "email", "password", "button")
	FormID        string // explicit form="..." attribute or enclosing <form id="...">
	StartOffset   int    // byte offset of '<' in the opening tag
	OpenTagEnd    int    // byte offset immediately after '>' of the opening tag
	CloseTagStart int    // byte offset of matching '</tag>' (equals OpenTagEnd for void elements)
	IsVoid        bool
}

// PageIndex holds all statically indexed elements and forms parsed from index.html.
type PageIndex struct {
	Elements map[string]ElementInfo
	Order    []string
	Forms    map[string]bool
}

var voidHTMLTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

type openElementFrame struct {
	tag       string
	elementID string
	formID    string
}

// ParsePageIndex scans rawHTML and builds a static PageIndex for compile-time
// validation and SSR element injection. Duplicate element IDs are rejected.
func ParsePageIndex(rawHTML string) (*PageIndex, error) {
	idx := &PageIndex{
		Elements: make(map[string]ElementInfo),
		Forms:    make(map[string]bool),
	}

	var stack []openElementFrame
	activeFormID := func() string {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].formID != "" {
				return stack[i].formID
			}
		}
		return ""
	}

	i := 0
	n := len(rawHTML)
	for i < n {
		lt := strings.IndexByte(rawHTML[i:], '<')
		if lt < 0 {
			break
		}
		start := i + lt

		// Skip HTML comments <!-- ... -->
		if strings.HasPrefix(rawHTML[start:], "<!--") {
			end := strings.Index(rawHTML[start+4:], "-->")
			if end < 0 {
				break
			}
			i = start + 4 + end + 3
			continue
		}

		// Skip declarations like <!DOCTYPE html>
		if strings.HasPrefix(rawHTML[start:], "<!") || strings.HasPrefix(rawHTML[start:], "<?") {
			gt := strings.IndexByte(rawHTML[start:], '>')
			if gt < 0 {
				break
			}
			i = start + gt + 1
			continue
		}

		gt := findTagClose(rawHTML, start)
		if gt < 0 {
			break
		}
		tagBody := strings.TrimSpace(rawHTML[start+1 : gt])
		i = gt + 1

		if tagBody == "" {
			continue
		}

		// Closing tag </tag>
		if strings.HasPrefix(tagBody, "/") {
			closeTag := strings.ToLower(strings.TrimSpace(tagBody[1:]))
			for s := len(stack) - 1; s >= 0; s-- {
				if stack[s].tag == closeTag {
					if stack[s].elementID != "" {
						info := idx.Elements[stack[s].elementID]
						info.CloseTagStart = start
						idx.Elements[stack[s].elementID] = info
					}
					stack = stack[:s]
					break
				}
			}
			continue
		}

		selfClosing := strings.HasSuffix(tagBody, "/")
		if selfClosing {
			tagBody = strings.TrimSpace(tagBody[:len(tagBody)-1])
		}

		tagName, attrs := parseTagAndAttrs(tagBody)
		if tagName == "" {
			continue
		}
		isVoid := selfClosing || voidHTMLTags[tagName]

		idVal := strings.TrimSpace(attrs["id"])
		formAttr := strings.TrimSpace(attrs["form"])
		typeAttr := strings.ToLower(strings.TrimSpace(attrs["type"]))

		effectiveForm := formAttr
		if effectiveForm == "" && tagName != "form" {
			effectiveForm = activeFormID()
		}
		if tagName == "form" && idVal != "" {
			idx.Forms[idVal] = true
			effectiveForm = idVal
		}
		if formAttr != "" {
			idx.Forms[formAttr] = true
		}

		if idVal != "" {
			if _, dup := idx.Elements[idVal]; dup {
				return nil, fmt.Errorf("element: duplicate element id %q in index.html", idVal)
			}
			info := ElementInfo{
				ID:            idVal,
				Tag:           tagName,
				Type:          typeAttr,
				FormID:        effectiveForm,
				StartOffset:   start,
				OpenTagEnd:    gt + 1,
				CloseTagStart: gt + 1,
				IsVoid:        isVoid,
			}
			idx.Elements[idVal] = info
			idx.Order = append(idx.Order, idVal)
		}

		if !isVoid {
			frameForm := ""
			if tagName == "form" && idVal != "" {
				frameForm = idVal
			}
			stack = append(stack, openElementFrame{
				tag:       tagName,
				elementID: idVal,
				formID:    frameForm,
			})
		}
	}

	return idx, nil
}

// HasElement reports whether id exists in index.html.
func (p *PageIndex) HasElement(id string) bool {
	_, ok := p.Elements[id]
	return ok
}

// ValidateElement ensures id exists in index.html.
func (p *PageIndex) ValidateElement(id string) error {
	if _, ok := p.Elements[id]; !ok {
		return fmt.Errorf("element: id %q not found in sibling index.html", id)
	}
	return nil
}

// ValidateHook enforces compile-time rules for onRender and onClick element hooks.
func (p *PageIndex) ValidateHook(elementID, hookName, formID string) error {
	info, ok := p.Elements[elementID]
	if !ok {
		return fmt.Errorf("element: id %q not found in sibling index.html", elementID)
	}

	switch hookName {
	case "onRender":
		if formID != "" {
			return fmt.Errorf("element: .form(%q) is not allowed on onRender for %q (forms execute in onClick)", formID, elementID)
		}
		return nil

	case "onClick":
		if !isClickableElement(info) {
			return fmt.Errorf("element: onClick cannot bind to <%s id=%q> (expected button or interactive trigger)", info.Tag, elementID)
		}
		if formID != "" {
			if !p.Forms[formID] {
				return fmt.Errorf("element: form %q referenced by %q not found in index.html", formID, elementID)
			}
			if info.FormID != formID {
				return fmt.Errorf("element: button %q does not belong to form %q in index.html", elementID, formID)
			}
		}
		return nil

	default:
		return fmt.Errorf("element: unsupported hook %q (allowed: onRender, onClick)", hookName)
	}
}

// ValidateFormField ensures fieldID is an input/textarea/select belonging to formID.
func (p *PageIndex) ValidateFormField(formID, fieldID string) error {
	if formID == "" {
		return fmt.Errorf("element: cannot read .value() from %q without .form(\"<form_id>\") on onClick", fieldID)
	}
	info, ok := p.Elements[fieldID]
	if !ok {
		return fmt.Errorf("element: form field %q not found in sibling index.html", fieldID)
	}
	if info.Tag != "input" && info.Tag != "textarea" && info.Tag != "select" {
		return fmt.Errorf("element: %q (<%s>) is not a form input field", fieldID, info.Tag)
	}
	if info.FormID != formID {
		return fmt.Errorf("element: field %q does not have form=%q in index.html", fieldID, formID)
	}
	return nil
}

// ValidateForwardTarget verifies that .forwardToElement(targetID) references a real element.
func (p *PageIndex) ValidateForwardTarget(targetID string) error {
	return p.ValidateElement(targetID)
}

func isClickableElement(info ElementInfo) bool {
	if info.Tag == "button" || info.Tag == "a" {
		return true
	}
	if info.Tag == "input" && (info.Type == "button" || info.Type == "submit") {
		return true
	}
	return false
}

func findTagClose(s string, start int) int {
	inSingle := false
	inDouble := false
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '>':
			if !inSingle && !inDouble {
				return i
			}
		}
	}
	return -1
}

func parseTagAndAttrs(tagBody string) (string, map[string]string) {
	attrs := make(map[string]string)
	i := 0
	n := len(tagBody)

	// Read tag name.
	for i < n && !isASCIIWhitespace(tagBody[i]) {
		i++
	}
	tagName := strings.ToLower(tagBody[:i])

	for i < n {
		for i < n && isASCIIWhitespace(tagBody[i]) {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isASCIIWhitespace(tagBody[i]) && tagBody[i] != '=' {
			i++
		}
		attrName := strings.ToLower(tagBody[nameStart:i])

		for i < n && isASCIIWhitespace(tagBody[i]) {
			i++
		}
		if i >= n || tagBody[i] != '=' {
			if attrName != "" {
				attrs[attrName] = ""
			}
			continue
		}
		i++ // skip '='
		for i < n && isASCIIWhitespace(tagBody[i]) {
			i++
		}
		if i >= n {
			break
		}

		var val string
		if tagBody[i] == '"' || tagBody[i] == '\'' {
			quote := tagBody[i]
			i++
			valStart := i
			for i < n && tagBody[i] != quote {
				i++
			}
			val = tagBody[valStart:i]
			if i < n {
				i++ // skip closing quote
			}
		} else {
			valStart := i
			for i < n && !isASCIIWhitespace(tagBody[i]) {
				i++
			}
			val = tagBody[valStart:i]
		}
		if attrName != "" {
			attrs[attrName] = val
		}
	}

	return tagName, attrs
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
