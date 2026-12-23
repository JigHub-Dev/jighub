package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// AdminAccessVM es la página.
type AdminAccessVM struct {
	vbase.Page
	Rows          []AdminAccessRow
	Total         int
	Admins, No2FA bool
	Days          string // días sin actividad; vacío: sin filtrar
	Prev, Next    string
	CSV           string // la misma selección, para bajarla
	Filtered      bool
}

// AdminAccessRow es una cuenta.
type AdminAccessRow struct {
	Handle, Way, Seen      string
	Agent, Admin, Disabled bool
	NoSecondStep           bool
	Sessions, Tokens       int
}
