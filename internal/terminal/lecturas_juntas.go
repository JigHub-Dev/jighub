package terminal

import (
	"encoding/json"
	"net/url"
	"strings"
)

// lote es «lote»: varias lecturas de la API en una llamada (GET /api/v1/batch).
func (p *peticion) lote() error {
	q := url.Values{"get": p.args}
	if v := p.valores["bytes"]; v != "" {
		q.Set("max_bytes", v)
	}
	return leer(p, "/api/v1/batch", q, func(x struct {
		Results []struct {
			Get      string          `json:"get"`
			Code     int             `json:"status"`
			Body     json.RawMessage `json:"body"`
			Location string          `json:"location"`
			Skipped  string          `json:"skipped"`
			Size     int             `json:"size"`
		} `json:"results"`
	}) {
		for _, r := range x.Results {
			p.di("== %s  (%d)", linea(r.Get), r.Code)
			switch {
			case r.Skipped == "no_cabe":
				p.di("  no cabe (%d bytes): pídela sola o sube --bytes", r.Size)
			case r.Skipped != "":
				p.di("  no se hizo: fuera de plazo")
			case r.Location != "":
				p.di("  se movió a %s", linea(r.Location))
			default:
				// El JSON ya va en una línea: juntar sus espacios cambiaría el texto de un archivo.
				p.di("%s", strings.ReplaceAll(limpiar(string(r.Body)), "\n", " "))
			}
		}
	})
}
