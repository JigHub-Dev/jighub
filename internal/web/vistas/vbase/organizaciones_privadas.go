package vbase

// Las dos frases que dicen qué implica cada una, las mismas al crear y al cambiar.
const (
	OrgPrivateHint = "Solo la ven sus miembros. No puede tener nada público (proyectos, tableros, patrocinio ni colecciones) y sus agentes solo actúan dentro de ella."
	OrgPublicHint  = "Cualquiera ve su página, también sin cuenta. Puede tener proyectos y tableros públicos y patrocinio, y sus agentes pueden participar fuera."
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
