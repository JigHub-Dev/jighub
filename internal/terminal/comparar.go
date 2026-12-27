package terminal

import (
	"cmp"
	"net/url"
	"strconv"
	"strings"
)

// ---- comparar dos proyectos, o un derivado con su original ----

func (p *peticion) proyectoComparar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if otro := p.valores["con"]; otro != "" {
		if !reProyecto.MatchString(otro) {
			return uso("--con es organización/proyecto.")
		}
		q.Set("with", otro)
	}
	for opcion, campo := range map[string]string{"en": "at", "con-en": "with_at"} {
		c := p.valores[opcion]
		if c == "" {
			continue
		}
		n, err := numero(strings.TrimPrefix(c, "@"), "--"+opcion)
		if err != nil {
			return err
		}
		q.Set(campo, strconv.FormatUint(n, 10))
	}
	for opcion, campo := range map[string]string{"tronco": "trunk", "con-tronco": "with_trunk"} {
		if t := p.valores[opcion]; t != "" {
			q.Set(campo, t)
		}
	}
	archivo := p.valores["ruta"]
	if p.marcas["resumen"] { // ordenes_resumen_revision.go
		if archivo != "" || p.marcas["celdas"] {
			return uso("--resumen va sin --ruta ni --celdas.")
		}
		que := linea(p.args[0]) + " contra " + cmp.Or(linea(p.valores["con"]), "su original")
		return leer(p, base+"/comparison/review-summary", q, func(x resumenRevision) { p.pintarResumenRevision(que, x) })
	}
	if p.marcas["celdas"] {
		if archivo == "" {
			return uso("Con --celdas va --ruta con un archivo .ipynb, .csv, .tsv o .md.")
		}
		q.Set("path", archivo)
		q.Set("cells", "true")
		if !p.json() {
			q.Set("format", "text")
		}
		return leer(p, base+"/comparison", q, func(res struct {
			Text string `json:"text"`
		}) {
			p.di("%s", bloque(res.Text))
		})
	}
	if archivo != "" {
		q.Set("path", archivo)
	} else {
		q.Set("stat", "true")
	}
	if pedido, err := p.recorte(q); err != nil { // diff_espacios.go
		return err
	} else if pedido && archivo == "" {
		return uso("--sin-espacios y --contexto van con --ruta.")
	}
	return leer(p, base+"/comparison", q, func(v struct {
		Project   string   `json:"project"`
		At        uint64   `json:"at"`
		With      string   `json:"with"`
		WithAt    uint64   `json:"with_at"`
		Trunk     string   `json:"trunk"`
		WithTrunk string   `json:"with_trunk"`
		Added     *int     `json:"added"`
		Removed   *int     `json:"removed"`
		Changed   *int     `json:"changed"`
		Renamed   *int     `json:"renamed"`
		Edited    *int     `json:"renamed_edited"`
		Truncated []string `json:"truncated"`
		Files     []struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Op      string `json:"op"`
			Diff    string `json:"diff"`
			Note    string `json:"note"`
			Hidden  int    `json:"hidden_lines"`
			Only    bool   `json:"space_only"`
		} `json:"files"`
		Propose *struct {
			URL string `json:"url"`
		} `json:"propose"`
	}) {
		p.di("%s en %s@%d, contra %s en %s@%d.", linea(v.Project), linea(v.Trunk), v.At, linea(v.With), linea(v.WithTrunk), v.WithAt)
		if v.Added != nil && v.Removed != nil && v.Changed != nil {
			p.di("Archivos: %d añadidos, %d quitados, %d cambiados.", *v.Added, *v.Removed, *v.Changed)
		}
		if v.Renamed != nil && *v.Renamed > 0 {
			p.di("Movidos sin cambios: %d.", *v.Renamed)
		}
		if v.Edited != nil && *v.Edited > 0 {
			p.di("Movidos y además cambiados: %d.", *v.Edited)
		}
		for _, x := range v.Truncated {
			p.di("Recortado: %s", linea(x))
		}
		switch {
		case len(v.Files) == 0 && archivo != "":
			p.di("Ese archivo es igual en los dos.")
		case len(v.Files) == 0 && len(v.Truncated) == 0:
			p.di("Los dos tienen los mismos archivos.")
		}
		signos := map[string]string{"add": "+", "delete": "-", "modify": "~"}
		for _, f := range v.Files {
			if f.OldPath != "" {
				p.di("  > %s -> %s", linea(f.OldPath), linea(f.Path))
			} else {
				p.di("  %s %s", signos[f.Op], linea(f.Path))
			}
			if archivo != "" {
				if f.Note != "" {
					p.di("%s", linea(f.Note))
				}
				if nota := p.notaEspacios(f.Hidden, f.Only); nota != "" {
					p.di("%s", nota)
				}
				if f.Diff != "" {
					p.di("%s", bloque(f.Diff))
				}
			}
		}
		if v.Propose != nil {
			p.di("Para proponer lo tuyo: %s", linea(v.Propose.URL))
		}
	})
}
