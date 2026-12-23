package vbase

import (
	"jighub/internal/community"
)

// AwaitingReplyVM es la página «Esperan respuesta».
type AwaitingReplyVM struct {
	Page
	Ref  ProjectRef
	Days int
	Rows []AwaitingReplyRow
	More bool
}

// AwaitingReplyRow es una cosa que espera.
type AwaitingReplyRow struct {
	community.Awaiting
	Href, Meta string // Meta: qué es, por qué espera y de quién
}
