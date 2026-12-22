package terminal

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
)

// La wiki: listar y buscar páginas, leerlas y escribirlas. Editar pide --version, la que se leyó: si la página ya va por otra,
// el servidor no cambia nada.

type paginaWiki struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Snippet string `json:"snippet"`
	Rev     int    `json:"rev"`
	By      string `json:"by"`
	URL     string `json:"url"`
}

func (p *peticion) wikiRuta() (string, error) {
	base, err := p.proyecto(0)
	return base + "/wiki", err
}

// paginaRuta es la de la página del segundo argumento (su dirección).
func (p *peticion) paginaRuta() (string, error) {
	base, err := p.wikiRuta()
	if err != nil {
		return "", err
	}
	if slices.Contains([]string{"", ".", ".."}, p.args[1]) {
		return "", uso("Esa página no vale.")
	}
	return base + "/pages/" + url.PathEscape(p.args[1]), nil
}

func (p *peticion) paginas() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	ruta, vacio := base+"/pages", "La wiki no tiene páginas."
	if v := p.valores["buscar"]; v != "" {
		ruta, vacio = base+"/search", "Ninguna página coincide."
		q.Set("q", v)
	}
	return lista(p, ruta, q, vacio, func(w paginaWiki) {
		p.di("%s", partes(linea(w.Slug), linea(w.Title), arroba(w.By)))
		p.cuerpo(w.Snippet)
	})
}

func (p *peticion) paginaVer() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	destino := p.valores["a"]
	return leer(p, ruta, nil, func(w paginaWiki) {
		p.di("%s", partes(linea(w.Title), "versión "+strconv.Itoa(w.Rev), arroba(w.By)))
		p.di("%s", linea(w.URL))
		if destino == "" {
			p.cuerpo(w.Body)
			return
		}
		// El texto tal cual, para editarlo y devolverlo. No pisa nada.
		f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			p.di("No se guardó en %s: ya existe o no se puede escribir ahí.", linea(destino))
			return
		}
		defer f.Close()
		if _, err := f.WriteString(w.Body); err != nil {
			p.di("No se pudo escribir %s.", linea(destino))
			return
		}
		p.di("Texto guardado en %s.", linea(destino))
	})
}

func (p *peticion) paginaCrear() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	in := map[string]any{"title": p.valores["titulo"], "body": texto, "note": p.valores["nota"]}
	return hecho(p, http.MethodPost, base+"/pages", nil, in, func(w paginaWiki) { p.di("Página creada: %s", linea(w.URL)) })
}

func (p *peticion) paginaEditar() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	titulo := p.valores["titulo"]
	if texto == "" && titulo == "" {
		return uso("Di qué cambiar: --titulo, --texto o --texto-de.")
	}
	// El servidor pide además cuál es la página, por si cambió de dirección.
	var actual paginaWiki
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	if json.Unmarshal(datos, &actual) != nil || actual.ID == "" {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	in := map[string]any{"base_rev": v, "page_id": actual.ID, "note": p.valores["nota"]}
	if texto != "" {
		in["body"] = texto
	}
	if titulo != "" {
		in["title"] = titulo
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(w paginaWiki) { p.di("Guardada, versión %d: %s", w.Rev, linea(w.URL)) })
}
