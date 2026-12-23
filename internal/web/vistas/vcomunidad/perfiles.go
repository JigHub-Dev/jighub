package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// BlockedVM es la lista de cuentas que una persona bloqueó.
type BlockedVM struct {
	vbase.Page
	Rows []BlockedRow
}

// BlockedRow es una cuenta bloqueada.
type BlockedRow struct {
	ID     string
	Handle string
	Name   string
	Kind   string
	At     time.Time
}
