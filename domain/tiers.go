package domain

import (
	"strconv"
	"strings"
)

// TierCodeFromName chooses a free code. Callers hold the tier catalogue lock
// until the tier is stored. Renaming a tier keeps its existing code.
func TierCodeFromName(name string, used []string) string {
	base := SlugFromName(name)
	if base == "" {
		base = "tier"
	}
	occupied := make(map[string]bool, len(used))
	for _, code := range used {
		occupied[code] = true
	}
	code := base
	for suffix := 2; occupied[code]; suffix++ {
		tail := "-" + strconv.Itoa(suffix)
		prefix := base
		if len(prefix)+len(tail) > 63 {
			prefix = prefix[:63-len(tail)]
		}
		code = strings.TrimRight(prefix, "-") + tail
	}
	return code
}
