package vbase

import (
	"jighub/internal/store"
)

// FormerMembersVM es la lista de quienes se quitaron hace poco.
type FormerMembersVM struct {
	OrgVM
	Rows []store.ListFormerMembersRow
	Days int
}
