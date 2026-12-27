package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// orgDepsShown es cuántos avisos se pintan; el resto sale por la API.
const OrgDepsShown = 200

// OrgDepsVM es el dato de la página.
type OrgDepsVM struct {
	vbase.Page
	Slug, Name string
	Severity   string   // filtro
	Allowed    int      // proyectos cuyos avisos ve quien mira
	Unchecked  []string // «proyecto (ecosistemas)» que aún no se han revisado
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

var orgDepsFilters = []struct {
	Value, Query string
	Label        idioma.Texto
}{
	{"", "", textos.OrgCDepTodos}, {"critical", "?gravedad=critical", textos.OrgCDepCriticos}, {"high", "?gravedad=high", textos.OrgCDepAltos},
	{"medium", "?gravedad=medium", textos.OrgCDepMedios}, {"low", "?gravedad=low", textos.OrgCDepBajos}, {"unknown", "?gravedad=unknown", textos.OrgCDepSinClasificar},
}
