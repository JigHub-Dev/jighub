package terminal

// jh verificacion roturas: qué pruebas se rompieron al tocar un archivo o carpeta (internal/api/pruebas_ruta.go).

import (
	"net/url"
	"strings"
)

var ordenVerificacionRoturas = orden{ruta: "verificacion roturas", args: "<org/proyecto> <ruta>", n: 2, hacer: (*peticion).verificacionRoturas,
	ayuda: "Las pruebas que se rompieron en cambios que tocaron ese archivo o carpeta, según las reversiones e incidentes que jig guarda."}

func (p *peticion) verificacionRoturas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/verification/path-failures", url.Values{"path": {p.args[1]}}, func(x struct {
		Attributed int `json:"attributed"`
		Tests      []struct {
			Test    string   `json:"test"`
			Changes []uint64 `json:"changes"`
		} `json:"tests"`
		Limits []string `json:"limits"`
	}) {
		switch {
		case x.Attributed == 0:
			p.di("jig no tiene roturas atribuidas a ningún cambio: no hay de qué sacar nada.")
		case len(x.Tests) == 0:
			p.di("Ninguna de las %d roturas atribuidas que jig entrega es de un cambio que tocara esa ruta.", x.Attributed)
		}
		for _, t := range x.Tests {
			txs := make([]string, len(t.Changes))
			for i, tx := range t.Changes {
				txs[i] = "@" + n10(tx)
			}
			p.di("%s", partes(linea(t.Test), strings.Join(txs, " ")))
		}
		p.di("")
		for _, l := range x.Limits {
			p.di("%s", linea(l))
		}
	})
}
