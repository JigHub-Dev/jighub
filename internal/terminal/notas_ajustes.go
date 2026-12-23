package terminal

// `jh version ajustes-notas`: cómo se agrupan las notas generadas de las versiones (GET y PUT …/release-note-settings).

import (
	"net/http"
	"strings"
)

func ordenesNotasAjustes() []orden {
	return []orden{
		{ruta: "version ajustes-notas", args: "<org/proyecto>", opts: "[--secciones T | --secciones-de ARCHIVO] [--excluir A,B] [--por-omision] [--visto M]", n: 1,
			valores: []string{"secciones", "secciones-de", "excluir", "visto"}, marcas: []string{"por-omision"}, hacer: (*peticion).ajustesNotas,
			ayuda: "Cómo se agrupan las notas generadas: las secciones, en orden, y las etiquetas que dejan un cambio fuera. --secciones es una por línea,\n«Título = etiqueta, etiqueta»; --excluir, las etiquetas que excluyen (vacío, ninguna). Lo que no mandes se queda; --por-omision\nvuelve a las de fábrica. Cambiarlo pide project.settings. Sin opciones, los enseña.\nCon --visto (la marca que enseña al leerlos) no pisa lo que otro cambió desde entonces."},
	}
}

type seccionNotas struct {
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
}

type ajustesNotasAPI struct {
	Sections []seccionNotas `json:"sections"`
	Exclude  []string       `json:"exclude"`
	Default  bool           `json:"default"`
}

func (p *peticion) pintarAjustesNotas(a ajustesNotasAPI) {
	if a.Default {
		p.di("Secciones de fábrica:")
	} else {
		p.di("Secciones:")
	}
	for _, s := range a.Sections {
		p.di("  %s = %s", linea(s.Title), linea(strings.Join(s.Labels, ", ")))
	}
	if len(a.Exclude) > 0 {
		p.di("Fuera de las notas: %s", linea(strings.Join(a.Exclude, ", ")))
	}
}

// nombresSueltos parte «a, b» en sus nombres, sin vacíos.
func nombresSueltos(texto string) []string {
	out := []string{}
	for _, n := range strings.Split(texto, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func (p *peticion) ajustesNotas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/release-note-settings"
	_, directas := p.valores["secciones"]
	_, deArchivo := p.valores["secciones-de"]
	excluir, hayExcluir := p.valores["excluir"]
	if p.marcas["por-omision"] {
		if directas || deArchivo || hayExcluir {
			return uso("--por-omision va solo.")
		}
		return escribirSiSigue(p, http.MethodPut, ruta, map[string]any{"sections": []seccionNotas{}, "exclude": []string{}}, "", "version ajustes-notas", p.pintarAjustesNotas)
	}
	if !directas && !deArchivo && !hayExcluir {
		if _, hay := p.valores["visto"]; hay {
			return uso("--visto va con lo que cambias: --secciones, --secciones-de, --excluir o --por-omision.")
		}
		return leerConMarca(p, ruta, p.pintarAjustesNotas)
	}
	secciones := []seccionNotas{}
	if directas || deArchivo {
		texto, err := p.texto("secciones", false)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(texto, "\n") {
			if l = strings.TrimSpace(l); l == "" {
				continue
			}
			titulo, etiquetas, hay := strings.Cut(l, "=")
			if !hay || strings.TrimSpace(titulo) == "" {
				return uso("Cada sección es «Título = etiqueta, etiqueta», una por línea.")
			}
			secciones = append(secciones, seccionNotas{Title: strings.TrimSpace(titulo), Labels: nombresSueltos(etiquetas)})
		}
	}
	// La API cambia las dos listas a la vez: lo que no se manda se lee y se deja como está.
	var ahora ajustesNotasAPI
	leida, err := p.leerParaCambiar(ruta, &ahora)
	if err != nil {
		return err
	}
	if !directas && !deArchivo && !ahora.Default { // las de fábrica se quedan de fábrica: se mandan vacías
		secciones = ahora.Sections
	}
	fuera := ahora.Exclude
	if hayExcluir {
		fuera = nombresSueltos(excluir)
	}
	if fuera == nil {
		fuera = []string{}
	}
	return escribirSiSigue(p, http.MethodPut, ruta, map[string]any{"sections": secciones, "exclude": fuera}, leida, "version ajustes-notas", p.pintarAjustesNotas)
}
