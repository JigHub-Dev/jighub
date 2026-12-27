package vbase

import (
	"jighub/internal/textos"
)

// Las dos frases que dicen qué implica cada una, las mismas al crear y al cambiar.
var (
	OrgPrivateHint = textos.OrgEPistaPrivada
	OrgPublicHint  = textos.OrgEPistaPublica
)

// OrgVisibilityVM es el control de la página de presentación.
type OrgVisibilityVM struct {
	Action   string
	Private  bool
	Blockers []OrgBlockerGroup // lo que impide hacerla privada
	Back     string            // adónde volver al hacerla pública
}

// OrgBlockerGroup es una clase de cosas públicas que hay que resolver antes.
type OrgBlockerGroup struct {
	Title string
	Items []OrgBlockerVM
}

// OrgBlockerVM es una cosa pública que hay que resolver antes.
type OrgBlockerVM struct{ Label, Href string }
