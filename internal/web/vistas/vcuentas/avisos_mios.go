package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

type MyCodeVM struct {
	Page vbase.Page
	Rows []MyCodeRow
}

type MyCodeRow struct {
	ID, Project, Href, Path, What string
	Hidden                        bool
}
