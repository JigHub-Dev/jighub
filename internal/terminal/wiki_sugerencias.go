package terminal

// «pagina sugerir» y «pagina sugerencia…»: las sugerencias a una wiki que no se puede editar, y resolverlas.

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

func ordenesWikiSugerencias() []orden {
	const una = "<org/proyecto> <número>"
	return []orden{
		{ruta: "pagina sugerir", args: "<org/proyecto> [página]", opts: "--texto T|--texto-de ARCHIVO [--titulo T] [--version V] [--nota N]", n: 1, mas: 1,
			valores: []string{"titulo", "texto", "texto-de", "version", "nota"}, hacer: (*peticion).paginaSugerir,
			ayuda: "Sugiere un cambio en una wiki que no puedes editar; sin página, una nueva (con --titulo). --version es la que leíste con «pagina ver»."},
		{ruta: "pagina sugerencias", args: argsProyecto, opts: optPagina + " [--estado E]", n: 1, valores: append(slices.Clone(paginadas), "estado"), hacer: (*peticion).paginaSugerencias,
			ayuda: "Las sugerencias a la wiki que puedes ver: las tuyas, o todas si mantienes. E: abierta, aceptada, rechazada o retirada."},
		{ruta: "pagina sugerencia", args: una, n: 2, hacer: (*peticion).paginaSugerencia,
			ayuda: "Una sugerencia, con la diferencia entre la página de ahora y el texto sugerido."},
		{ruta: "pagina sugerencia aceptar", args: una, opts: "[--version V] [--reemplazar]", n: 2, valores: []string{"version"}, marcas: []string{"reemplazar"}, hacer: (*peticion).paginaSugerenciaAceptar,
			ayuda: "La guarda como versión nueva, firmada por quien sugirió. --version es la vigente; --reemplazar, si la página cambió después."},
		{ruta: "pagina sugerencia rechazar", args: una, opts: "--motivo M", n: 2, valores: []string{"motivo"}, hacer: (*peticion).paginaSugerenciaRechazar,
			ayuda: "Rechaza una sugerencia diciendo por qué."},
		{ruta: "pagina sugerencia retirar", args: una, n: 2, hacer: (*peticion).paginaSugerenciaRetirar,
			ayuda: "Borra el texto de una sugerencia tuya, o de una ya rechazada si mantienes. No se deshace y lo hace una persona."},
	}
}

type sugerenciaWiki struct {
	Number    int       `json:"number"`
	New       bool      `json:"new"`
	Page      string    `json:"page"`
	Title     string    `json:"title"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
	State     string    `json:"state"`
	Reason    string    `json:"reason"`
	Rev       int       `json:"rev"`
	Stale     bool      `json:"stale"`
	Withheld  bool      `json:"withheld"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
	Body      string    `json:"body"`
	Diff      string    `json:"diff"`
}

// sugerenciaRuta es la de la sugerencia del segundo argumento.
func (p *peticion) sugerenciaRuta() (string, error) {
	base, err := p.wikiRuta()
	if err != nil {
		return "", err
	}
	n, err := numero(p.args[1], "el número")
	if err != nil {
		return "", err
	}
	return base + "/suggestions/" + n10(n), nil
}

func (p *peticion) paginaSugerir() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	in := map[string]any{"body": texto, "title": p.valores["titulo"], "note": p.valores["nota"]}
	if len(p.args) > 1 {
		v, err := numero(p.valores["version"], "--version")
		if err != nil {
			return err
		}
		in["page"], in["base_rev"] = p.args[1], v
	} else if strings.TrimSpace(p.valores["titulo"]) == "" {
		return uso("Una página nueva necesita --titulo.")
	}
	return hecho(p, http.MethodPost, base+"/suggestions", nil, in, func(s sugerenciaWiki) {
		p.di("Sugerencia %d enviada: %s", s.Number, linea(s.URL))
	})
}

func (p *peticion) paginaSugerencias() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	return lista(p, base+"/suggestions", q, "No hay sugerencias que puedas ver.", func(s sugerenciaWiki) {
		p.di("%s", partes(strconv.Itoa(s.Number), linea(enclaro.F(s.State)), arroba(s.By), fecha(s.CreatedAt), sugerenciaDe(s), linea(s.Title)))
	})
}

// sugerenciaDe dice sobre qué es.
func sugerenciaDe(s sugerenciaWiki) string {
	switch {
	case s.Withheld:
		return "(su página ya no está a la vista)"
	case s.New:
		return "página nueva"
	}
	return linea(s.Page)
}

func (p *peticion) paginaSugerencia() error {
	ruta, err := p.sugerenciaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, url.Values{}, func(s sugerenciaWiki) {
		p.di("%s", partes("sugerencia "+strconv.Itoa(s.Number), linea(enclaro.F(s.State)), arroba(s.By), sugerenciaDe(s), linea(s.Title)))
		p.di("%s", linea(s.URL))
		if s.Note != "" {
			p.di("Por qué: %s", linea(s.Note))
		}
		if s.Reason != "" {
			p.di("Motivo del rechazo: %s", linea(s.Reason))
		}
		if s.State == "abierta" && !s.New && !s.Withheld {
			p.di("Versión vigente de la página: %d (es --version al aceptar).", s.Rev)
		}
		if s.Stale {
			p.di("La página cambió después: aceptar pide --reemplazar.")
		}
		switch {
		case s.Diff != "":
			p.diff(s.Diff)
		case s.Body != "":
			p.cuerpo(s.Body)
		}
	})
}

func (p *peticion) paginaSugerenciaAceptar() error {
	ruta, err := p.sugerenciaRuta()
	if err != nil {
		return err
	}
	in := map[string]any{"overwrite": p.marcas["reemplazar"]}
	if v, hay := p.valores["version"]; hay {
		n, err := numero(v, "--version")
		if err != nil {
			return err
		}
		in["base_rev"] = n
	}
	return hecho(p, http.MethodPost, ruta+"/accept", nil, in, func(s sugerenciaWiki) { p.di("Aceptada: %s", linea(s.URL)) })
}

func (p *peticion) paginaSugerenciaRechazar() error {
	ruta, err := p.sugerenciaRuta()
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Falta --motivo.")
	}
	return hecho(p, http.MethodPost, ruta+"/reject", nil, map[string]any{"reason": motivo}, func(struct{}) { p.di("Rechazada.") })
}

func (p *peticion) paginaSugerenciaRetirar() error {
	ruta, err := p.sugerenciaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Texto borrado.") })
}
