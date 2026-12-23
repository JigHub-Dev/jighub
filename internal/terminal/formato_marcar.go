package terminal

import "net/http"

// cambioFormato apunta un @N en la lista de solo formato, o lo quita (internal/api/autoria_formato_marcar.go).
func (p *peticion) cambioFormato() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	metodo := http.MethodPut
	if p.marcas["quitar"] {
		metodo = http.MethodDelete
	}
	return hecho(p, metodo, ruta+"/format-only", nil, nil, func(x struct {
		Tx       uint64 `json:"tx"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
	}) {
		switch {
		case x.Proposal > 0:
			p.di("No entró al tronco: quedó como propuesta #%d.", x.Proposal)
		case x.Pending:
			p.di("No entró todavía: espera la aprobación %s.", linea(x.Approval))
		default:
			p.di("Lista de solo formato cambiada en @%d.", x.Tx)
		}
	})
}
