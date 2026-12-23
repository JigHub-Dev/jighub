package vrevision

import (
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// AgentBatchVM es la pantalla: el formulario y, tras enviarlo, lo que se hizo con cada nombre.
type AgentBatchVM struct {
	vbase.Page
	Base, List   string // la ruta del formulario y la lista de agentes a la que se vuelve
	Org          *store.Organization
	Orgs         []store.Organization
	Roles        []authz.Role // en la organización y en los proyectos
	Perms        []vbase.PermOpt
	Projects     []vbase.ProjectOpt
	TTLDays      []int
	Form         AgentBatchForm
	Error        string
	Done         []AgentBatchRow
	Secrets      string // una línea «agente<tabulador>token» por cada token creado; solo se ve en esta respuesta
	SecretsCount int
}

// AgentBatchForm es lo escrito, para no perderlo si algo no vale.
type AgentBatchForm struct {
	Names, Bio, Resp  string
	Role, ProjectRole authz.Role
	PerHour, MaxFiles string
	Token, OnlyThese  bool
	TokenName         string
	Days              int
}

// AgentBatchRow es un nombre del envío.
type AgentBatchRow struct {
	Handle, Href string // Href: vacío si no se creó
	Secret       string
	Problems     []string
}
