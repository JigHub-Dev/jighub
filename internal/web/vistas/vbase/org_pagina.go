package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
	"time"
)

// OrgAboutVM son los campos del editor.
type OrgAboutVM struct {
	Name        string
	Description string
	Website     string
	Links       [community.MaxProfileLinks]LinkSlot
	ForMembers  string // texto en markdown que solo ven los miembros
	Location    string // org_contacto.go de community
	Email       string
}

// OrgSearchVM es la búsqueda entre los proyectos de la página: `buscar` y `orden` en la dirección.
type OrgSearchVM struct {
	On    bool // se ofrece: hay bastantes proyectos o ya se está buscando
	Query string
	Order string // "" (el de siempre) | nombre | estrellas | actividad
}

func OrgOrderOptions(ctx context.Context) []AuditOption {
	return []AuditOption{{Value: "", Label: textos.OrgEOrdenHabitual.T(ctx)}, {Value: "nombre", Label: textos.OrgEOrdenNombre.T(ctx)},
		{Value: "estrellas", Label: textos.OrgEOrdenEstrellas.T(ctx)}, {Value: "actividad", Label: textos.OrgEOrdenActividad.T(ctx)}}
}

// OrgReleaseVM es una versión publicada en uno de sus proyectos.
type OrgReleaseVM struct {
	Project, Href, Tag, Title string
	At                        time.Time
}

// OrgListingVM es lo que ve un miembro sobre sí mismo junto a la lista: si sale y cómo cambiarlo.
type OrgListingVM struct {
	Action        string
	Listed        bool
	ProfileHidden bool // con el perfil oculto no sale en ningún caso
}
