package terminal

// ---- colecciones ----

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type coleccion struct {
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Org         string   `json:"org"`
	Projects    int      `json:"projects"`
	URL         string   `json:"url"`
	AllProjects []string `json:"all_projects"`
	Items       []struct {
		Org     string `json:"org"`
		Project string `json:"project"`
	} `json:"items"`
}

func ordenesColecciones() []orden {
	const nota = " Pide ser dueño de la organización y el permiso de curar colecciones; las de la instalación se curan en la web."
	return []orden{
		{ruta: "colecciones", opts: optPagina, valores: paginadas, hacer: (*peticion).colecciones, ayuda: "Las colecciones de proyectos públicos."},
		{ruta: "coleccion ver", args: "<dirección>", n: 1, hacer: (*peticion).coleccionVer, ayuda: "Una colección con sus proyectos."},
		{ruta: "coleccion crear", args: "<organización>", opts: "--titulo T [--descripcion T] [--direccion D] [--proyectos org/a,org/b]", n: 1,
			valores: []string{"titulo", "descripcion", "direccion", "proyectos"}, hacer: (*peticion).coleccionCrear, ayuda: "Crea una colección de una organización." + nota},
		{ruta: "coleccion editar", args: "<dirección>", opts: "[--titulo T] [--descripcion T] [--proyectos org/a,org/b] " + optLista, n: 1,
			valores: append([]string{"titulo", "descripcion", "proyectos"}, enLista...), hacer: (*peticion).coleccionEditar,
			ayuda: "Cambia una colección. --proyectos reemplaza la lista; --poner y --quitar añaden y sacan." + nota},
		{ruta: "coleccion borrar", args: "<dirección>", n: 1, hacer: (*peticion).coleccionBorrar, ayuda: "Borra la lista, no sus proyectos." + nota},
	}
}

// porComas separa una lista escrita con comas.
func porComas(s string) []string {
	return slices.DeleteFunc(strings.Split(s, ","), func(x string) bool { return strings.TrimSpace(x) == "" })
}

func (p *peticion) coleccionRuta() (string, error) {
	slug := p.args[0]
	if slices.Contains([]string{"", ".", ".."}, slug) {
		return "", uso("Esa dirección no vale.")
	}
	return "/api/v1/collections/" + url.PathEscape(slug), nil
}

func (p *peticion) colecciones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/collections", q, nil, func(l struct {
		Data []coleccion `json:"data"`
		Next string      `json:"next_cursor"`
	}) {
		for _, c := range l.Data {
			p.di("%s  %s (%d proyectos)", linea(c.Slug), linea(c.Title), c.Projects)
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) pintaColeccion(c coleccion) {
	p.di("%s: %s", linea(c.Slug), linea(c.Title))
	if c.Org != "" {
		p.di("De %s", linea(c.Org))
	}
	if c.Description != "" {
		p.di("%s", linea(c.Description))
	}
	proyectos := c.AllProjects
	if len(proyectos) == 0 {
		for _, i := range c.Items {
			proyectos = append(proyectos, i.Org+"/"+i.Project)
		}
	}
	for _, x := range proyectos {
		p.di("  %s", linea(x))
	}
	p.di("%s", linea(c.URL))
}

func (p *peticion) coleccionVer() error {
	ruta, err := p.coleccionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, p.pintaColeccion)
}

func (p *peticion) coleccionCrear() error {
	if strings.TrimSpace(p.valores["titulo"]) == "" {
		return uso("Falta --titulo.")
	}
	in := map[string]any{"org": p.args[0], "title": p.valores["titulo"], "description": p.valores["descripcion"], "slug": p.valores["direccion"],
		"projects": porComas(p.valores["proyectos"])}
	return hecho(p, http.MethodPost, "/api/v1/collections", nil, in, p.pintaColeccion)
}

func (p *peticion) coleccionEditar() error {
	ruta, err := p.coleccionRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	for opcion, campo := range map[string]string{"titulo": "title", "descripcion": "description"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = v
		}
	}
	for opcion, campo := range map[string]string{"proyectos": "projects", "poner": "add_projects", "quitar": "remove_projects"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = porComas(v)
		}
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --descripcion, --proyectos, --poner o --quitar.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, p.pintaColeccion)
}

func (p *peticion) coleccionBorrar() error {
	ruta, err := p.coleccionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Colección borrada.") })
}
