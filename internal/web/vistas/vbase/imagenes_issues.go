package vbase

import (
	"context"
)

type IssueImagesKey struct{}

// issueImagesOn dice a las plantillas si se pueden subir imágenes a los issues (JIGHUB_ISSUE_IMAGES).
func IssueImagesOn(ctx context.Context) bool {
	on, _ := ctx.Value(IssueImagesKey{}).(bool)
	return on
}
