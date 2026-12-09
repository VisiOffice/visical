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
	"changelog":   {},
	"cli":         {},
	"compare":     {},
	"contact":     {},
	"dashboard":   {},
	"docs":        {},
	"download":    {},
	"embed":       {},
	"favicon.ico": {},
	"features":    {},
	"health":      {},
	"help":        {},
	"legal":       {},
	"login":       {},
	"logout":      {},
	"mcp":         {},
	"open-source": {},
	"pricing":     {},
	"privacy":     {},
	"public":      {},
	"roadmap":     {},
	"robots.txt":  {},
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
	"teams":       {},
	"terms":       {},
	"visical":     {},
	"visioffice":  {},
	"vs":          {},
	"webhooks":    {},
	"well-known":  {},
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
