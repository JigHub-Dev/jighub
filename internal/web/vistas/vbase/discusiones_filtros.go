package vbase

import (
	"jighub/internal/codesearch"
	"strings"
)

// discProjectOf es la organización y el proyecto de una búsqueda guardada de uno solo («proyecto:org/nombre»).
func discProjectOf(f codesearch.DiscussionFilter) (org, project string, ok bool) {
	if len(f.Projects) != 1 {
		return "", "", false
	}
	org, project, ok = strings.Cut(f.Projects[0], "/")
	if !ok || org == "" || project == "" || (f.Org != "" && !strings.EqualFold(f.Org, org)) {
		return "", "", false
	}
	return org, project, true
}
