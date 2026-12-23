package vbase

import (
	"jighub/internal/store"
)

// OrgAwaitingVM es la pantalla.
type OrgAwaitingVM struct {
	Page
	Org  store.Organization
	Days int
	Rows []AwaitingReplyRow
	// Of es el proyecto de cada fila, en el mismo orden.
	Of   []string
	More bool
}
