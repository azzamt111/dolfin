package element

import (
	"fmt"
	"sort"
	"strings"
)

const (
	bundleHeaderPrefix = "<!-- DOLFIN_BUNDLE_V1 "
	pageStartPrefix    = "<!-- DOLFIN_PAGE_START route=\""
	pageStartSuffix    = "\" -->"
	pageEndPrefix      = "<!-- DOLFIN_PAGE_END route=\""
	pageEndSuffix      = "\" -->"
)

// BuildPageBundle packs multiple page index.html files into a single compiled
// frontend/app_<uuid>.html artifact keyed by route path.
func BuildPageBundle(buildUUID string, pages map[string]string) string {
	routes := make([]string, 0, len(pages))
	for r := range pages {
		routes = append(routes, r)
	}
	sort.Strings(routes)

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%suuid=%s -->\n", bundleHeaderPrefix, buildUUID))
	for _, route := range routes {
		b.WriteString(pageStartPrefix)
		b.WriteString(route)
		b.WriteString(pageStartSuffix)
		b.WriteByte('\n')
		content := pages[route]
		b.WriteString(content)
		if !strings.HasSuffix(content, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(pageEndPrefix)
		b.WriteString(route)
		b.WriteString(pageEndSuffix)
		b.WriteByte('\n')
	}
	return b.String()
}

// ParsePageBundle extracts all route -> HTML pages from a compiled
// frontend/app_<uuid>.html bundle.
func ParsePageBundle(raw string) (map[string]string, error) {
	pages := make(map[string]string)
	pos := 0
	for {
		startIdx := strings.Index(raw[pos:], pageStartPrefix)
		if startIdx < 0 {
			break
		}
		startIdx += pos
		routeStart := startIdx + len(pageStartPrefix)
		routeEnd := strings.Index(raw[routeStart:], pageStartSuffix)
		if routeEnd < 0 {
			return nil, fmt.Errorf("element bundle: malformed page start marker at byte %d", startIdx)
		}
		route := raw[routeStart : routeStart+routeEnd]
		bodyStart := routeStart + routeEnd + len(pageStartSuffix)
		if bodyStart < len(raw) && raw[bodyStart] == '\n' {
			bodyStart++
		}

		endMarker := pageEndPrefix + route + pageEndSuffix
		bodyEnd := strings.Index(raw[bodyStart:], endMarker)
		if bodyEnd < 0 {
			return nil, fmt.Errorf("element bundle: missing end marker for route %q", route)
		}
		pages[route] = strings.TrimSuffix(raw[bodyStart:bodyStart+bodyEnd], "\n")
		pos = bodyStart + bodyEnd + len(endMarker)
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("element bundle: no pages found in compiled frontend HTML")
	}
	return pages, nil
}
