package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// FormatMarkVM es la página que apunta @Tx en la lista o lo quita.
type FormatMarkVM struct {
	vbase.Page
	Tx                 uint64
	Motive             string // el de @Tx
	Action, CancelHref string
	Listed             bool
	Direct             bool
	Alert              string
}
