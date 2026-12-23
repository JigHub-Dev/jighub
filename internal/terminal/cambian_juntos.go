package terminal

import (
	"net/url"
	"strings"
)

// cambiaCon es «cambia-con»: qué suele cambiar junto con unos archivos (separados por comas).
func (p *peticion) cambiaCon() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": strings.Split(p.args[1], ",")}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/related-files", q, func(x struct {
		Changes int `json:"changes"`
		Files   []struct {
			Path     string `json:"path"`
			With     string `json:"with"`
			Together int    `json:"together"`
			Of       int    `json:"of"`
		} `json:"files"`
	}) {
		if len(x.Files) == 0 {
			p.di("Ningún otro archivo suele cambiar con esos (%d cambios mirados).", x.Changes)
			return
		}
		p.di("Sobre %d cambios:", x.Changes)
		for _, f := range x.Files {
			p.di("%s (con %s: %d de %d)", linea(f.Path), linea(f.With), f.Together, f.Of)
		}
	})
}
