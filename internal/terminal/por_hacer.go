package terminal

// jh por-hacer: los TODO y FIXME del código con quién los escribió (internal/api/por_hacer.go).

import (
	"net/url"
	"strconv"
	"strings"
)

func (p *peticion) porHacerCodigo() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	for from, to := range map[string]string{"ruta": "path", "marca": "tag", "pagina": "page"} {
		if v := strings.TrimSpace(p.valores[from]); v != "" {
			q.Set(to, v)
		}
	}
	return leer(p, base+"/todos", q, func(x struct {
		Tx    uint64 `json:"tx"`
		Total int    `json:"total"`
		Page  int    `json:"page"`
		Pages int    `json:"pages"`
		More  bool   `json:"more"`
		Part  bool   `json:"partial"`
		Items []struct {
			Path  string `json:"path"`
			Line  int    `json:"line"`
			Text  string `json:"text"`
			Tx    uint64 `json:"tx"`
			Agent string `json:"agent"`
		} `json:"items"`
	}) {
		at := ""
		if v := p.valores["tronco"]; v != "principal" {
			at = linea(v)
		}
		p.di("%d líneas con TODO o FIXME en %s@%s (página %d de %d).", x.Total, at, n10(x.Tx), x.Page, x.Pages)
		for _, it := range x.Items {
			who := ""
			if it.Tx > 0 {
				who = "@" + n10(it.Tx) + " " + linea(it.Agent)
			}
			p.di("%s", partes(linea(it.Path)+":"+strconv.Itoa(it.Line), who, linea(it.Text)))
		}
		if x.More {
			p.di("Hay más de las que se recogen: acota con --ruta.")
		}
		if x.Part {
			p.di("No se miraron todos los archivos.")
		}
	})
}
