package terminal

// ---- el año de actividad de una cuenta ----

import (
	"net/http"
)

type actividadCuentas struct {
	Lands     int `json:"lands"`
	Issues    int `json:"issues"`
	Proposals int `json:"proposals"`
	Reviews   int `json:"reviews"`
	Reverted  int `json:"reverted"`
	Total     int `json:"total"`
}

func (p *peticion) cuentaActividad() error {
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/users/"+name+"/contributions", nil, nil, func(u struct {
		Handle      string `json:"handle"`
		Kind        string `json:"kind"`
		Model       string `json:"declared_model"`
		Responsible struct {
			Handle string `json:"handle"`
		} `json:"responsible"`
		Models []struct {
			Model string `json:"model"`
			Lands int    `json:"lands"`
		} `json:"models"`
		Totals actividadCuentas `json:"totals"`
		Weeks  []struct {
			Week string `json:"week"`
			actividadCuentas
		} `json:"weeks"`
		Projects []struct {
			Project  string `json:"project"`
			Lands    int    `json:"lands"`
			Kept     int    `json:"kept"`
			Green    int    `json:"green"`
			Reviewed int    `json:"reviewed"`
		} `json:"projects"`
	}) {
		kind := "persona"
		if u.Kind == "agent" {
			kind = "agente"
			if u.Responsible.Handle != "" {
				kind += ", responde " + linea(u.Responsible.Handle)
			}
		}
		p.di("@%s  (%s)", linea(u.Handle), kind)
		if u.Model != "" {
			p.di("Modelo que declara su responsable: %s", linea(u.Model))
		}
		for _, m := range u.Models {
			p.di("Modelo anotado en sus cambios: %s (%d)", linea(m.Model), m.Lands)
		}
		t := u.Totals
		p.di("Último año: %d (cambios %d, issues resueltos %d, propuestas unidas %d, revisiones %d). Revertidos, que no suman: %d.",
			t.Total, t.Lands, t.Issues, t.Proposals, t.Reviews, t.Reverted)
		for _, w := range u.Weeks {
			if w.Total > 0 || w.Reverted > 0 {
				p.di("  semana del %s: %d (revertidos %d)", linea(w.Week), w.Total, w.Reverted)
			}
		}
		for _, x := range u.Projects {
			p.di("%s: cambios %d, siguen %d, en verde %d, aprobados por una persona %d", linea(x.Project), x.Lands, x.Kept, x.Green, x.Reviewed)
		}
	})
}
