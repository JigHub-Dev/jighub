package vcuentas

import (
	"jighub/internal/aparatos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// SecurityLogVM es la pantalla del registro. En las filas, Actor dice quién lo hizo.
type SecurityLogVM struct {
	vbase.Page
	Rows   []vbase.AuditRow
	Form   vadmin.AuditForm // Action es el tipo elegido
	Kinds  []vbase.AuditOption
	Active bool
	Next   string
	CSV    string
	Window string
	// Credential: el registro es solo el de ese token o sesión.
	Credential *aparatos.Item
}
