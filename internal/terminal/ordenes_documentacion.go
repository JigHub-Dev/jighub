package terminal

// «documentacion»: la ayuda de la instalación desde la terminal. «ayuda» sigue siendo la de las órdenes de este programa.

import (
	"net/url"
	"regexp"
	"strings"

	"jighub/internal/terminalid"
)

var reAyudaPagina = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func ordenesDocumentacion() []orden {
	return []orden{
		{ruta: "documentacion", hacer: (*peticion).documentacion,
			ayuda: "El índice de la ayuda de esta instalación, la misma de /ayuda."},
		{ruta: "documentacion buscar", args: "<texto>", n: 1, hacer: (*peticion).documentacionBuscar,
			ayuda: "Busca en la ayuda: todas las palabras, sin distinguir tildes ni mayúsculas. Varias, entre comillas."},
		{ruta: "documentacion ver", args: "<página>", n: 1, hacer: (*peticion).documentacionVer,
			ayuda: "El texto de una página de la ayuda, por su nombre (el final de /ayuda/<nombre>). Con #apartado, solo ese apartado."},
		ordenNovedadesDeVersion(), // novedades_producto.go
	}
}

type paginaDeAyuda struct {
	Page    string `json:"page"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Group   string `json:"group"`
	Snippet string `json:"snippet"`
	Body    string `json:"body"`
	Section string `json:"section"`
	Anchor  string `json:"anchor"`
}

func (p *peticion) documentacion() error {
	return leer(p, "/api/v1/help", nil, func(l struct {
		Data []paginaDeAyuda `json:"data"`
	}) {
		grupo := ""
		for _, x := range l.Data {
			if x.Group != grupo {
				grupo = x.Group
				p.di("%s", linea(grupo))
			}
			p.di("  %s: %s", linea(x.Page), linea(x.Title))
		}
		p.di("\nUna página: %s documentacion ver <página>.", terminalid.Nombre)
	})
}

func (p *peticion) documentacionBuscar() error {
	q := strings.TrimSpace(p.args[0])
	if q == "" {
		return uso("Escribe lo que buscas.")
	}
	return leer(p, "/api/v1/help", url.Values{"q": {q}}, func(l struct {
		Data []paginaDeAyuda `json:"data"`
	}) {
		if len(l.Data) == 0 {
			p.di("Nada con «%s». Prueba con menos palabras.", linea(q))
		}
		for _, x := range l.Data {
			if x.Anchor != "" {
				p.di("%s#%s: %s, apartado «%s». %s", linea(x.Page), linea(x.Anchor), linea(x.Title), linea(x.Section), linea(x.Snippet))
				continue
			}
			p.di("%s: %s. %s", linea(x.Page), linea(x.Title), linea(x.Snippet))
		}
	})
}

func (p *peticion) documentacionVer() error {
	nombre, apartado, _ := strings.Cut(strings.TrimPrefix(p.args[0], "/ayuda/"), "#")
	if !reAyudaPagina.MatchString(nombre) || apartado != "" && !reAyudaPagina.MatchString(apartado) {
		return uso("La página se escribe como en su dirección, por ejemplo tokens. La lista: " + terminalid.Nombre + " documentacion")
	}
	var q url.Values
	if apartado != "" {
		q = url.Values{"section": {apartado}}
	}
	return leer(p, "/api/v1/help/"+nombre, q, func(x paginaDeAyuda) {
		if x.Anchor != "" {
			p.di("%s, apartado «%s»\n", linea(x.Title), linea(x.Section))
		} else {
			p.di("%s\n%s\n", linea(x.Title), linea(x.Summary))
		}
		p.di("%s", strings.TrimRight(limpiar(x.Body), "\n"))
	})
}
