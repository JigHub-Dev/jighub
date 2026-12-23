package vtrabajo

import (
	"jighub/internal/boards"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// BoardsVM es el dato de la lista de tableros de una organización.
type BoardsVM struct {
	vbase.Page
	Org       store.Organization
	Base      string
	Items     []boards.Board
	CanCreate bool
	// CanPublish: quien mira puede hacer público un tablero (mayPublishBoard).
	CanPublish bool
}
