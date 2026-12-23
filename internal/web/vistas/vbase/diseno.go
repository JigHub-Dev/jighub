package vbase

import (
	"jighub/internal/diseno"
	"time"
)

const (
	DesignSandbox  = "allow-top-navigation-by-user-activation"
	DesignCacheTTL = 15 * time.Second
	DesignMemory   = 8 << 20
)

// savedDesign es lo que se guarda: con «bloques», el HTML y el CSS salen de tema y bloques al pintar.
type SavedDesign struct {
	Mode   string         `json:"modo"` // bloques | codigo
	HTML   string         `json:"html,omitempty"`
	CSS    string         `json:"css,omitempty"`
	Theme  diseno.Theme   `json:"tema"`
	Blocks []diseno.Block `json:"bloques,omitempty"`
}

func (d SavedDesign) Source() (string, string) { return d.SourceFor(diseno.Blocks) }

// sourceFor es el HTML y el CSS que se pintan, con los bloques que admite el diseño.
func (d SavedDesign) SourceFor(allowed []string) (string, string) {
	if d.Mode == "codigo" {
		return d.HTML, d.CSS
	}
	return diseno.GenerateFor(d.Theme, d.Blocks, allowed)
}

// DesignVM es la pantalla donde se diseña el perfil propio.
type DesignVM struct {
	Page      Page
	Handle    string
	Org       string // la organización que se diseña (diseno_org.go); vacío: el perfil propio
	OrgHidden bool   // esa organización es privada
	Design    SavedDesign
	Published bool
	Changed   bool // el borrador no es lo publicado
	CanUndo   bool
	Public    bool // el perfil se ve sin cuenta: sin eso el diseño no se enseña
	Withdrawn bool // la instalación lo retiró por moderación: se puede editar el borrador, pero no se ve
	Notes     []string
	Hidden    []string // bloques sin colocar
	Focus     string   // el botón que recibe el foco: «subir:fijados»
}

func orValue(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
