package terminal

// Las búsquedas de código guardadas, que avisan cuando aparece algo nuevo.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const rutaBusquedas = "/api/v1/user/saved-searches"

type busquedaGuardada struct {
	ID    string `json:"id"`
	Query string `json:"query"`
	Regex bool   `json:"regex"`
	Case  bool   `json:"case"`
	Word  bool   `json:"word"`
	// Proyectos de los que no avisa por tener demasiadas coincidencias, dicho en una frase.
	Warning string `json:"warning"`
	Off     bool   `json:"off"`
	URL     string `json:"url"` // solo al guardarla
}

func (p *peticion) pintarBusqueda(x busquedaGuardada) {
	var opts []string
	if x.Regex {
		opts = append(opts, "regex")
	}
	if x.Case {
		opts = append(opts, p.tr("mayúsculas"))
	}
	if x.Word {
		opts = append(opts, "palabra")
	}
	p.di("%s", partes(linea(x.ID), linea(x.Query), strings.Join(opts, ", ")))
	if x.Off {
		p.di("  apagada, no avisa: el token con el que se guardó se revocó o venció. Usa «busqueda quitar» y guárdala otra vez.")
	}
	if x.Warning != "" {
		p.di("  %s", linea(x.Warning))
	}
}

func (p *peticion) busquedas() error {
	return leer(p, rutaBusquedas, nil, func(d struct {
		Searches []busquedaGuardada `json:"searches"`
	}) {
		if len(d.Searches) == 0 {
			p.di("No tienes búsquedas guardadas.")
		}
		for _, x := range d.Searches {
			p.pintarBusqueda(x)
		}
	})
}

func (p *peticion) busquedaGuardar() error {
	cuerpo := map[string]any{"query": p.args[0], "regex": p.marcas["regex"], "case": p.marcas["mayusculas"], "word": p.marcas["palabra"]}
	return hecho(p, http.MethodPost, rutaBusquedas, nil, cuerpo, func(x busquedaGuardada) {
		p.di("Guardada. Te avisará de lo que aparezca desde ahora.")
		p.pintarBusqueda(x)
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
		p.paraDeshacer("busqueda quitar", x.ID)
	})
}

func (p *peticion) busquedaQuitar() error {
	id := strings.TrimSpace(p.args[0])
	if id == "" || id == "." || id == ".." {
		return uso("El id es el que da «busquedas».")
	}
	return hecho(p, http.MethodDelete, rutaBusquedas+"/"+url.PathEscape(id), nil, nil, func(struct{}) { p.di("Quitada.") })
}

func rutaDeBusqueda(id, parte string) (string, error) {
	if id = strings.TrimSpace(id); id == "" || id == "." || id == ".." {
		return "", uso("El id es el que da «busquedas».")
	}
	return rutaBusquedas + "/" + url.PathEscape(id) + "/" + parte, nil
}

// puntosPorProyecto es cuántos, los más nuevos, se enseñan de cada proyecto.
const puntosPorProyecto = 20

func (p *peticion) busquedaEvolucion() error {
	ruta, err := rutaDeBusqueda(p.args[0], "evolution")
	if err != nil {
		return err
	}
	if p.marcas["csv"] {
		return p.bajarCortable(ruta, url.Values{"format": {"csv"}}, p.tr("Descárgala en la web."))
	}
	type punto struct {
		Tx      uint64 `json:"tx"`
		Lines   int    `json:"lines"`
		Files   int    `json:"files"`
		Partial bool   `json:"partial"`
	}
	return leer(p, ruta, nil, func(d struct {
		Query    string `json:"query"`
		Summary  string `json:"summary"`
		Sampling int    `json:"sampling"`
		Projects []struct {
			Project string  `json:"project"`
			Points  []punto `json:"points"`
		} `json:"projects"`
	}) {
		p.di("%s", linea(d.Query))
		p.di("%s", linea(d.Summary))
		if d.Sampling > 0 {
			p.di("Faltan %d cambios anteriores por contar.", d.Sampling)
		}
		for _, x := range d.Projects {
			p.di("%s", linea(x.Project))
			desde := max(len(x.Points)-puntosPorProyecto, 0)
			if desde > 0 {
				p.di("  (%d puntos anteriores: con --csv salen todos)", desde)
			}
			for _, c := range x.Points[desde:] {
				marca := ""
				if c.Partial {
					marca = p.tr("al menos ")
				}
				p.di("  @%d  %s%d líneas, %d archivos", c.Tx, marca, c.Lines, c.Files)
			}
		}
	})
}

func (p *peticion) busquedaMeta() error {
	ruta, err := rutaDeBusqueda(p.args[0], "goal")
	if err != nil {
		return err
	}
	var meta *int
	if v := p.args[1]; v != "ninguna" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return uso("La meta es un número de líneas (0 o más) o «ninguna».")
		}
		meta = &n
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"goal": meta}, func(struct{}) {
		if meta == nil {
			p.di("Meta quitada.")
			return
		}
		p.di("Meta guardada: te avisará cuando las coincidencias de un proyecto suban.")
	})
}

func (p *peticion) busquedaMuestra() error {
	ruta, err := rutaDeBusqueda(p.args[0], "sample")
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["desde"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--desde")
		if err != nil {
			return err
		}
		cuerpo["since"] = n
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(d struct {
		Points int `json:"points"`
	}) {
		p.di("Pedido: se contarán %d cambios anteriores en los próximos minutos.", d.Points)
	})
}
