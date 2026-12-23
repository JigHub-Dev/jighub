package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// OrgDepsUseVM es el dato de la página.
type OrgDepsUseVM struct {
	vbase.Page
	Slug                     string
	Package, Ecosystem, Only string // lo que se busca; Only: la versión
	Rows                     []OrgDepUse
	Projects                 int // en cuántos proyectos está
	More                     bool
}

// OrgDepUse es una fila: un proyecto con el paquete en un archivo.
type OrgDepUse struct {
	deps.Dependent
	In, Href string
}

var depsEcosystems = []string{"npm", "Go", "crates.io", "PyPI", "RubyGems", "Maven", "Packagist", "NuGet"}

func orgDepsUseHref(org, ecosystem, name string) string {
	return "/orgs/" + org + "/dependencias/uso?" + url.Values{"nombre": {name}, "ecosistema": {ecosystem}}.Encode()
}
