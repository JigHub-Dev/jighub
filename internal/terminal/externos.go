package terminal

// Quitar a un colaborador externo: DELETE /api/v1/orgs/{org}/outside-collaborators/{cuenta}.

import (
	"net/http"
	"net/url"
	"strings"
)

func (p *peticion) organizacionExternoQuitar() error {
	ruta, err := p.rutaOrg("/outside-collaborators")
	if err != nil {
		return err
	}
	cuenta := strings.TrimPrefix(p.args[1], "@")
	if cuenta == "" || cuenta == "." || cuenta == ".." || strings.ContainsAny(cuenta, "/?#%") {
		return uso("La cuenta se escribe con su nombre.")
	}
	q := url.Values{}
	if proyecto := p.valores["proyecto"]; proyecto != "" {
		q.Set("project", proyecto)
	}
	if p.marcas["confirmar"] {
		q.Set("confirm", "true")
	}
	return hecho(p, http.MethodDelete, ruta+"/"+url.PathEscape(cuenta), q, nil, func(r struct {
		Account  string   `json:"account"`
		Projects []string `json:"projects"`
		Removed  bool     `json:"removed"`
	}) {
		if r.Removed {
			p.di("@%s ya no llega a: %s", linea(r.Account), linea(strings.Join(r.Projects, ", ")))
			return
		}
		p.di("@%s dejaría de llegar a: %s", linea(r.Account), linea(strings.Join(r.Projects, ", ")))
		p.di("No se quitó nada. Repite con --confirmar.")
	})
}
