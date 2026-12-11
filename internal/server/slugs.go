package server

import (
	"regexp"
	"strings"
)

// ReservedSlugs protects Astro marketing pages, API routes, and system paths
// on the root visical.app domain so no host or resource slug can collide with them.
var reservedSlugs = map[string]struct{}{
	"about":       {},
	"admin":       {},
	"agents":      {},
	"api":         {},
	"app":         {},
	"assets":      {},
	"auth":        {},
	"billing":     {},
	"blog":        {},
	"book":        {},
	"booking":     {},
	"bookings":    {},
	"calendar":    {},
	"calendars":   {},
	"changelog":   {},
	"cli":         {},
	"compare":     {},
	"contact":     {},
	"dashboard":   {},
	"developers":  {},
	"docs":        {},
	"download":    {},
	"embed":       {},
	"event-types": {},
	"favicon.ico": {},
	"features":    {},
	"health":      {},
	"help":        {},
	"legal":       {},
	"login":       {},
	"logout":      {},
	"mcp":         {},
	"oauth":       {},
	"open-source": {},
	"openings":    {},
	"pricing":     {},
	"privacy":     {},
	"public":      {},
	"resources":   {},
	"roadmap":     {},
	"robots.txt":  {},
	"route":       {},
	"schedules":   {},
	"security":    {},
	"self-host":   {},
	"settings":    {},
	"setup":       {},
	"signin":      {},
	"signup":      {},
	"sitemap.xml": {},
	"slots":       {},
	"static":      {},
	"status":      {},
	"support":     {},
	"t":           {},
	"teams":       {},
	"terms":       {},
	"visical":     {},
	"visioffice":  {},
	"vs":          {},
	"webhooks":    {},
	"well-known":  {},
	"workflows":   {},
}

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)

func ValidateSlug(slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	if !slugPattern.MatchString(s) {
		return false
	}
	_, reserved := reservedSlugs[s]
	return !reserved
}

func IsReservedSlug(slug string) bool {
	_, ok := reservedSlugs[strings.ToLower(strings.TrimSpace(slug))]
	return ok
}

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// normalizeSlug converts an arbitrary label or slug into a clean lowercase
// hyphenated URL slug suitable for resource paths (like routing form slugs).
func normalizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 64 {
		s = strings.TrimRight(s[:64], "-")
	}
	if len(s) < 2 {
		return ""
	}
	return s
}
