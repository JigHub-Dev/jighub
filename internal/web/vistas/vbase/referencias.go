package vbase

import (
	"github.com/a-h/templ"
	"jighub/internal/md"
)

// AutolinkRow es una regla en una pantalla.
type AutolinkRow struct {
	ID, Prefix, URL string
	// Hidden: es de la organización y el proyecto tiene una con el mismo prefijo, que es la que rige.
	Hidden bool
}

// AutolinksVM es la pestaña Referencias de los ajustes de un proyecto.
type AutolinksVM struct {
	ProjectSettingsVM
	Items []AutolinkRow
	Max   int
	// Inherited son las de la organización; solo se llenan para quien es de ella.
	Inherited []AutolinkRow
	CanOrg    bool // puede cambiar las de la organización
}

// OrgAutolinksVM es la pestaña Referencias de la organización.
type OrgAutolinksVM struct {
	OrgVM
	Items []AutolinkRow
	Max   int
}

// autolinked es un motivo o un título con sus referencias automáticas. No va dentro de un enlace.
func Autolinked(text string, rules []md.Autolink) templ.Component {
	return templ.Raw(md.AutolinkText(text, rules))
}
