package vbase

import (
	"jighub/internal/community"
	"jighub/internal/web/ui"
)

// AskingVM es la página.
type AskingVM struct {
	Page
	Rows       []community.AskingProject
	Total      int
	Logged     bool
	Everywhere bool
}

func askingName(p community.AskingProject) string { return ui.FullName(p.OrgSlug, p.Slug) }
