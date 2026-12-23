package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

type RelWatchMarker struct {
	Name, Tx    string
	On, Pattern bool
}

type RelWatchVM struct {
	vbase.Page
	Base     string
	Releases bool
	Markers  []RelWatchMarker
}
