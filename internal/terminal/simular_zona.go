package terminal

// Probar una zona protegida antes de ponerla en jig.toml.

import (
	"net/url"
	"strconv"
	"strings"
)

func (p *peticion) simularZona() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": p.args[1:]}
	if v := p.valores["ultimos"]; v != "" {
		q.Set("last", v)
	}
	return leer(p, base+"/rules/simulate", q, func(x struct {
		Looked  int `json:"looked"`
		Matched int `json:"matched"`
		Changes []struct {
			Tx    uint64   `json:"tx"`
			Agent string   `json:"agent"`
			Files []string `json:"files"`
			Total int      `json:"total"`
		} `json:"changes"`
	}) {
		p.di("Habría retenido %d de los últimos %d cambios.", x.Matched, x.Looked)
		for _, c := range x.Changes {
			mas := ""
			if c.Total > len(c.Files) {
				mas = " y " + strconv.Itoa(c.Total-len(c.Files)) + p.tr(" más")
			}
			p.di("@%d  %s  %d archivos: %s%s", c.Tx, linea(c.Agent), c.Total, linea(strings.Join(c.Files, ", ")), mas)
		}
		if x.Matched > len(x.Changes) {
			p.di("Hay más: se listan los %d más nuevos de %d. Con --ultimos N miras menos cambios hacia atrás.", len(x.Changes), x.Matched)
		}
	})
}
