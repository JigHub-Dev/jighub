package terminal

// `jh entorno comprobar`.

import (
	"net/url"
	"strings"
)

func (p *peticion) entornoComprobar() error {
	ruta, err := p.entornoRuta()
	if err != nil {
		return err
	}
	// Un número es un @N; lo demás, la etiqueta de una versión.
	q := url.Values{}
	if n := strings.TrimPrefix(p.args[2], "@"); strings.Trim(n, "0123456789") == "" || strings.HasPrefix(p.args[2], "@") {
		q.Set("tx", n)
	} else {
		q.Set("release", p.args[2])
	}
	return leer(p, ruta+"/check", q, func(x struct {
		Tx        uint64   `json:"tx"`
		Accepted  bool     `json:"accepted"`
		Refused   []string `json:"refused"`
		Approvals int      `json:"approvals_required"`
		Waiting   string   `json:"waiting"`
		Retires   bool     `json:"retires"`
	}) {
		if x.Accepted {
			p.di("Se admitiría el pedido de @%s.", n10(x.Tx))
		} else {
			p.di("Se negaría el pedido de @%s:", n10(x.Tx))
			for _, por := range x.Refused {
				p.di("  %s", linea(por))
			}
		}
		if x.Retires {
			p.di("Es anterior a lo puesto: lo decide una persona.")
		}
		if x.Approvals > 0 {
			p.di("Vistos buenos que harían falta: %d.", x.Approvals)
		}
		if x.Waiting != "" {
			p.di("%s", linea(x.Waiting))
		}
	})
}
