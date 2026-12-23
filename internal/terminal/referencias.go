package terminal

// Referencias automáticas («JIRA-123» como enlace): /api/v1/projects/{org}/{project}/autolinks y
// /api/v1/orgs/{org}/autolinks (docs/diseno/referencias-automaticas.md). Valida y da permiso el servidor.

import (
	"net/http"
	"net/url"
)

func ordenesReferencias() []orden {
	return []orden{
		{ruta: "referencias lista", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).referencias,
			ayuda: "Las referencias automáticas del proyecto. Pide el permiso de ajustes (project.settings)."},
		{ruta: "referencias organizacion", args: "<org>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).referenciasOrg,
			ayuda: "Las de la organización, que valen en todos sus proyectos."},
		{ruta: "referencias crear", args: "<org|org/proyecto> <prefijo> <plantilla>", n: 3, hacer: (*peticion).referenciaCrear,
			ayuda: "Con prefijo JIRA- y plantilla https://ejemplo.atlassian.net/browse/JIRA-<num>, «JIRA-123» sale como enlace. Entrecomilla la plantilla.\nCon el nombre de la organización vale para todos sus proyectos y pide org.defaults (se marca al aprobar «entrar»)."},
		{ruta: "referencias editar", args: "<org|org/proyecto> <id> <prefijo> <plantilla>", n: 4, hacer: (*peticion).referenciaEditar,
			ayuda: "Cambia una referencia; el id lo da «referencias lista»."},
		{ruta: "referencias borrar", args: "<org|org/proyecto> <id>", n: 2, hacer: (*peticion).referenciaBorrar, ayuda: "Quita una referencia."},
	}
}

type referenciaJSON struct {
	ID          string `json:"id"`
	Prefix      string `json:"prefix"`
	URLTemplate string `json:"url_template"`
}

func (p *peticion) pintaReferencia(x referenciaJSON) {
	p.di("%s  %s  %s", linea(x.ID), linea(x.Prefix), linea(x.URLTemplate))
}

func (p *peticion) listaReferencias(ruta string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay referencias automáticas.", p.pintaReferencia)
}

func (p *peticion) referencias() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.listaReferencias(base + "/autolinks")
}

func (p *peticion) referenciasOrg() error {
	if !reOrg.MatchString(p.args[0]) {
		return uso("La organización se escribe por su nombre corto.")
	}
	return p.listaReferencias("/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/autolinks")
}

// referenciasBase es la ruta del proyecto del argumento 0 o, sin barra, de la organización.
func (p *peticion) referenciasBase() (string, error) {
	if reOrg.MatchString(p.args[0]) {
		return "/api/v1/orgs/" + url.PathEscape(p.args[0]), nil
	}
	return p.proyecto(0)
}

// referenciaRuta es la de la referencia del argumento 1.
func (p *peticion) referenciaRuta() (string, error) {
	base, err := p.referenciasBase()
	if err != nil {
		return "", err
	}
	if !reID.MatchString(p.args[1]) {
		return "", uso("Ese id no vale: lo da «referencias lista».")
	}
	return base + "/autolinks/" + p.args[1], nil
}

func (p *peticion) referenciaCrear() error {
	base, err := p.referenciasBase()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/autolinks", nil, map[string]any{"prefix": p.args[1], "url_template": p.args[2]}, func(x referenciaJSON) {
		p.pintaReferencia(x)
		p.paraDeshacer("referencias borrar", p.args[0], x.ID)
	})
}

func (p *peticion) referenciaEditar() error {
	ruta, err := p.referenciaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, map[string]any{"prefix": p.args[2], "url_template": p.args[3]}, p.pintaReferencia)
}

func (p *peticion) referenciaBorrar() error {
	ruta, err := p.referenciaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Referencia quitada.") })
}
