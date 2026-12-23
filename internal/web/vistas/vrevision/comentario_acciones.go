package vrevision

import (
	"github.com/google/uuid"
	"jighub/internal/conv"
)

// citableView dice si un texto ya pintado se puede citar.
func CitableView(c conv.Comment) bool {
	return c.ID != uuid.Nil && c.Raw != "" && !c.Deleted && !c.Pending && c.Hidden == nil
}
