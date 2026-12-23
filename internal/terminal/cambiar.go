package terminal

import (
	"net/http"
	"strings"
)

// archivoCambiar cambia un trozo de un archivo sin bajarlo ni mandarlo entero (`edits` de POST …/commits).
func (p *peticion) archivoCambiar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := strings.Trim(p.args[1], "/")
	buscar, hayBuscar := p.valores["buscar"]
	por, hayPor := p.valores["por"]
	if !hayBuscar || !hayPor || buscar == "" {
		return uso(`Falta --buscar (el texto que hay) o --por (el que queda; "" lo quita).`)
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	for _, secreto := range []string{s.Token, s.Refresco} {
		if len(secreto) >= 8 && strings.Contains(por, secreto) {
			return uso("--por lleva el token de tu sesión: no se envía.")
		}
	}
	cambio := map[string]any{"old": buscar, "new": por}
	if p.marcas["todas"] {
		cambio["all"] = true
	}
	in := p.conMotivo(map[string]any{"motive": "Editar " + ruta, "files": []any{map[string]any{"path": ruta, "edits": []any{cambio}}}})
	if v := p.valores["base"]; v != "" {
		n, err := numero(strings.TrimPrefix(v, "@"), "--base")
		if err != nil {
			return err
		}
		in["base_tx"] = n
	}
	datos, err := p.api(http.MethodPost, base+"/commits", nil, in)
	if err != nil {
		return conDetalle(err)
	}
	return pintarRespuesta(p, datos, func(x escrito) {
		switch {
		case x.Proposal > 0:
			p.di("No entró directo: quedó como propuesta #%d. %s", x.Proposal, linea(x.URL))
			p.sigueLaPropuesta(x.Proposal)
		case x.Pending:
			p.di("Retenido por la aprobación %s: entra cuando la aprueben. %s", linea(x.Approval), linea(x.URL))
		default:
			p.di("Entró @%d. %s", x.Tx, linea(x.URL))
		}
		for _, w := range x.Warnings {
			p.di("Aviso: %s", linea(w))
		}
		p.avisosAlEscribir(x.alEscribir)
	})
}
