package terminal

// Las búsquedas guardadas de discusiones y de proyectos: las mismas órdenes que «issue vista», con su clase (kind).

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

func ordenesVistasBusqueda() []orden {
	return slices.Concat(
		ordenesVistasDe("discusion", "discusiones", "discusiones", (*peticion).correVistaDiscusiones),
		ordenesVistasDe("explorar", "proyectos", "proyectos", (*peticion).correVistaProyectos),
	)
}

func ordenesVistasDe(grupo, clase, nombre string, correr func(*peticion, string) error) []orden {
	return []orden{
		{ruta: grupo + " vistas", n: 0, hacer: func(p *peticion) error { return p.vistasDe(clase) },
			ayuda: "Tus búsquedas de " + nombre + " guardadas."},
		{ruta: grupo + " vista ver", args: "<id>", opts: optPagina, n: 1, valores: paginadas,
			hacer: func(p *peticion) error { return p.verVistaDe(clase, correr) }, ayuda: "Corre una búsqueda guardada."},
		{ruta: grupo + " vista crear", opts: "--nombre N --buscar Q", n: 0, valores: []string{"nombre", "buscar"},
			hacer: func(p *peticion) error { return p.crearVistaDe(clase) },
			ayuda: "Guarda una búsqueda de " + nombre + " con los filtros de su buscador («yo» eres tú)."},
		{ruta: grupo + " vista editar", args: "<id>", opts: "[--nombre N] [--buscar Q]", n: 1, valores: []string{"nombre", "buscar"},
			hacer: (*peticion).vistaIssuesEditar, ayuda: "Cambia el nombre o la búsqueda; lo que no digas se queda."},
		{ruta: grupo + " vista borrar", args: "<id>", n: 1, hacer: (*peticion).vistaIssuesBorrar, ayuda: "Borra una búsqueda guardada."},
	}
}

func (p *peticion) vistasDe(clase string) error {
	return leer(p, rutaVistasIssues, url.Values{"kind": {clase}}, func(d struct {
		Views []vistaIssues `json:"views"`
	}) {
		if len(d.Views) == 0 {
			p.di("No tienes búsquedas de %s guardadas.", clase)
		}
		for _, v := range d.Views {
			p.pintarVistaIssues(v)
		}
	})
}

func (p *peticion) verVistaDe(clase string, correr func(*peticion, string) error) error {
	if _, err := p.rutaVistaIssues(); err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, rutaVistasIssues, url.Values{"kind": {clase}}, nil)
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
		return fallo(salidaUso, "No tienes una búsqueda de "+clase+" con ese id.")
	}
	return correr(p, d.Views[i].Query)
}

func (p *peticion) correVistaDiscusiones(buscar string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", buscar)
	return p.listaHalladas(q, "Nada cumple esa búsqueda.")
}

func (p *peticion) correVistaProyectos(buscar string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", buscar)
	return lista(p, "/api/v1/explore", q, "Nada cumple esa búsqueda.", p.pintaExplorado)
}

func (p *peticion) crearVistaDe(clase string) error {
	nombre, buscar := p.valores["nombre"], p.valores["buscar"]
	if nombre == "" || buscar == "" {
		return fallo(salidaUso, "Faltan --nombre y --buscar.")
	}
	return hecho(p, http.MethodPost, rutaVistasIssues, nil, map[string]any{"name": nombre, "query": buscar, "kind": clase}, p.pintarVistaIssues)
}
