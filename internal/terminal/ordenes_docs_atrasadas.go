package terminal

// «docs-atrasadas»: la documentación que nombra archivos cambiados después de escribirla (GET …/stale-docs).

import (
	"net/url"
	"strings"
)

func (p *peticion) docsAtrasadas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["desde"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--desde")
		if err != nil {
			return err
		}
		q.Set("since", n10(n))
	}
	return leer(p, base+"/stale-docs", q, func(x struct {
		Tx    uint64 `json:"tx"`
		Stale []struct {
			Kind      string `json:"kind"`
			Page      string `json:"page"`
			Path      string `json:"path"`
			UpdatedTx uint64 `json:"updated_tx"`
			Changed   []struct {
				Path    string `json:"path"`
				Tx      uint64 `json:"tx"`
				Deleted bool   `json:"deleted"`
			} `json:"changed"`
			More int `json:"more"`
		} `json:"stale"`
		Pages     int  `json:"pages"`
		Files     int  `json:"files"`
		Truncated bool `json:"truncated"`
		Unread    bool `json:"unread"`
	}) {
		if len(x.Stale) == 0 {
			p.di("En @%d nada de lo mirado nombra archivos cambiados después (páginas de wiki: %d; archivos .md: %d).", x.Tx, x.Pages, x.Files)
		} else {
			p.di("En @%d, documentación que nombra archivos cambiados después (páginas de wiki miradas: %d; archivos .md: %d):", x.Tx, x.Pages, x.Files)
		}
		for _, d := range x.Stale {
			if d.Kind == "wiki" {
				p.di("  wiki %s", linea(d.Page))
			} else {
				p.di("  %s (escrito en @%d)", linea(d.Path), d.UpdatedTx)
			}
			for _, c := range d.Changed {
				borrado := ""
				if c.Deleted {
					borrado = " (borrado o movido)"
				}
				p.di("    %s @%d%s", linea(c.Path), c.Tx, borrado)
			}
			if d.More > 0 {
				p.di("    y %d rutas más", d.More)
			}
		}
		if x.Truncated {
			p.di("Quedó sin mirar o sin dar una parte (topes: 8 MiB de wiki, 300 archivos o 4 MiB de .md, 100 documentos): acota con --desde.")
		}
		if x.Unread {
			p.di("Algún archivo no se pudo leer ahora: vuelve a intentarlo.")
		}
	})
}
