package vbase

import (
	"jighub/internal/community"
	"jighub/internal/store"
	"strings"
)

// OrgHealthVM es la pantalla.
type OrgHealthVM struct {
	Page
	Org store.Organization
	H   community.OrgHealth
}

func orgHealthMissing(p community.ProjectHealth) string {
	if len(p.Missing) == 0 {
		return "No le falta nada."
	}
	labels := make([]string, len(p.Missing))
	for i, m := range p.Missing {
		labels[i] = m.Label
	}
	return "Falta: " + strings.Join(labels, ", ")
}
