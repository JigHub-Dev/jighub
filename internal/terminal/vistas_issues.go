package terminal

// Las búsquedas guardadas de «Issues» entre proyectos (/issues): de la cuenta, sin proyecto.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

const rutaVistasIssues = "/api/v1/user/issue-views"

func ordenesVistasIssues() []orden {
	return []orden{
		{ruta: "issue vistas", n: 0, hacer: (*peticion).vistasIssues,
			ayuda: "Tus búsquedas de issues guardadas, sobre todos los proyectos."},
		{ruta: "issue vista ver", args: "<id>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).vistaIssuesVer,
			ayuda: "Corre una búsqueda guardada: los issues que la cumplen ahora, de todos tus proyectos. «buscar-issues» es otra búsqueda\ny no entiende todos sus filtros."},
		{ruta: "issue vista crear", opts: "--nombre N --buscar Q", n: 0, valores: []string{"nombre", "buscar"}, hacer: (*peticion).vistaIssuesCrear,
			ayuda: "Guarda una búsqueda de issues de todos tus proyectos (la sintaxis de «buscar» en /issues; «yo» eres tú)."},
		{ruta: "issue vista editar", args: "<id>", opts: "[--nombre N] [--buscar Q]", n: 1, valores: []string{"nombre", "buscar"},
			hacer: (*peticion).vistaIssuesEditar, ayuda: "Cambia el nombre o la búsqueda; lo que no digas se queda."},
		{ruta: "issue vista borrar", args: "<id>", n: 1, hacer: (*peticion).vistaIssuesBorrar, ayuda: "Borra una búsqueda guardada."},
	}
}

type vistaIssues struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
}

func (p *peticion) pintarVistaIssues(v vistaIssues) {
	p.di("%s  %s  %s", linea(v.ID), linea(v.Name), linea(v.Query))
}

func (p *peticion) rutaVistaIssues() (string, error) {
	if !reID.MatchString(p.args[0]) {
		return "", fallo(salidaUso, "El id es el que enseña «issue vistas».")
	}
	return rutaVistasIssues + "/" + p.args[0], nil
}

func (p *peticion) vistasIssues() error {
	return leer(p, rutaVistasIssues, nil, func(d struct {
		Views []vistaIssues `json:"views"`
	}) {
		if len(d.Views) == 0 {
			p.di("No tienes búsquedas de issues guardadas.")
		}
		for _, v := range d.Views {
			p.pintarVistaIssues(v)
		}
	})
}

func (p *peticion) vistaIssuesVer() error {
	if _, err := p.rutaVistaIssues(); err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, rutaVistasIssues, nil, nil)
	if err != nil {
		return err
	}
	var d struct {
		Views []vistaIssues `json:"views"`
	}
	if json.Unmarshal(datos, &d) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	i := slices.IndexFunc(d.Views, func(v vistaIssues) bool { return strings.EqualFold(v.ID, p.args[0]) })
	if i < 0 {
		return fallo(salidaUso, "No tienes una búsqueda con ese id: «issue vistas» las enseña.")
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", d.Views[i].Query)
	type hallado struct {
		issue
		Org     string `json:"org"`
		Project string `json:"project"`
	}
	return lista(p, "/api/v1/issues", q, "Nada cumple esa búsqueda.", func(x hallado) {
		p.di("%s", partes(append([]string{linea(x.Org) + "/" + linea(x.Project)}, p.resumenIssue(x.issue)...)...))
	})
}

func (p *peticion) vistaIssuesCrear() error {
	nombre, buscar := p.valores["nombre"], p.valores["buscar"]
	if nombre == "" || buscar == "" {
		return fallo(salidaUso, "Faltan --nombre y --buscar.")
	}
	return hecho(p, http.MethodPost, rutaVistasIssues, nil, map[string]any{"name": nombre, "query": buscar}, func(v vistaIssues) {
		p.pintarVistaIssues(v)
		p.paraDeshacer("issue vista borrar", v.ID)
	})
}

func (p *peticion) vistaIssuesEditar() error {
	ruta, err := p.rutaVistaIssues()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["nombre"]; ok {
		cuerpo["name"] = v
	}
	if v, ok := p.valores["buscar"]; ok {
		cuerpo["query"] = v
	}
	if len(cuerpo) == 0 {
		return fallo(salidaUso, "Di qué cambia: --nombre o --buscar.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, p.pintarVistaIssues)
}

func (p *peticion) vistaIssuesBorrar() error {
	ruta, err := p.rutaVistaIssues()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrada.") })
}
