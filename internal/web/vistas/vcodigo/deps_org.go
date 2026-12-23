package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/web/vistas/vbase"
)

// orgDepsShown es cuántos avisos se pintan; el resto sale por la API.
const OrgDepsShown = 200

// OrgDepsVM es el dato de la página.
type OrgDepsVM struct {
	vbase.Page
	Slug, Name string
	Severity   string // filtro
	Allowed    int    // proyectos cuyos avisos ve quien mira
	Projects   []OrgDepProject
	Alerts     []OrgDepAlert
	More       bool
	Omitted    bool // hay más proyectos de los que se juntan
}

// OrgDepProject es un proyecto con avisos abiertos.
type OrgDepProject struct {
	Name, Href string
	Count      deps.OrgCount
}

// OrgDepAlert es un aviso con su proyecto.
type OrgDepAlert struct {
	deps.OrgAlert
	In, Href string // el proyecto
}

var orgDepsFilters = []struct{ Value, Query, Label string }{
	{"", "", "Todos"}, {"critical", "?gravedad=critical", "Críticos"}, {"high", "?gravedad=high", "Altos"},
	{"medium", "?gravedad=medium", "Medios"}, {"low", "?gravedad=low", "Bajos"}, {"unknown", "?gravedad=unknown", "Sin clasificar"},
}
