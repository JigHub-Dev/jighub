package terminal

// Sesiones y aparatos: lo que puede actuar con tu cuenta (o la del agente) sin volver a entrar, y cerrarlo.

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

const rutaSesiones = "/api/v1/user/sessions"

type aparato struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Account    string     `json:"account"`
	Name       string     `json:"name"`
	System     string     `json:"system"`
	ApprovedBy string     `json:"approved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	IP         string     `json:"ip"`
	LastIP     string     `json:"last_ip"`
	Current    bool       `json:"current"`
}

func (p *peticion) sesiones() error {
	return leer(p, rutaSesiones, nil, func(d struct {
		Sessions []aparato `json:"sessions"`
	}) {
		if len(d.Sessions) == 0 {
			p.di("No hay nada abierto.")
		}
		cuenta := ""
		for _, x := range d.Sessions {
			if x.Account != cuenta {
				cuenta = x.Account
				p.di("@%s", linea(cuenta))
			}
			uso := p.tr("sin usar")
			if x.LastUsedAt != nil {
				uso = "usado " + fecha(*x.LastUsedAt)
			}
			desde := x.LastIP
			if desde == "" {
				desde = x.IP
			}
			if desde != "" {
				desde = "desde " + desde
			}
			vence, actual, aprobada := "", "", ""
			if x.ExpiresAt != nil {
				if x.ExpiresAt.After(time.Now()) {
					vence = "vence " + fecha(*x.ExpiresAt)
				} else {
					vence = "caducada, ya no puede actuar"
				}
			}
			if x.Current {
				actual = "esta"
			}
			if x.ApprovedBy != "" {
				aprobada = p.tr("aprobada por @") + x.ApprovedBy
			}
			p.di("  %s", partes(linea(x.Kind), linea(x.ID), linea(x.Name), linea(x.System), uso, linea(desde), vence, linea(aprobada), actual))
		}
	})
}

func (p *peticion) sesionCerrar() error {
	clase, id := strings.TrimSpace(p.args[0]), strings.TrimSpace(p.args[1])
	for _, s := range []string{clase, id} {
		if s == "" || s == "." || s == ".." {
			return uso("La clase y el id son los que da «sesiones».")
		}
	}
	ruta := rutaSesiones + "/" + url.PathEscape(clase) + "/" + url.PathEscape(id)
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) {
		p.di("Cerrada.")
		// A un agente no se le habla de «tus agentes»: solo cierra lo suyo.
		if s, err := p.sesionVigente(""); err == nil && !strings.HasPrefix(s.Token, "jh_agt_") {
			p.di("Eso no para a tus agentes: los tokens que no cierres siguen activos. Para pararlos: %s/ajustes/agentes", s.Servidor)
		}
	})
}

func (p *peticion) sesionCerrarTodas() error {
	cuerpo := map[string]any{}
	if c := strings.TrimSpace(p.valores["cuenta"]); c != "" {
		cuerpo["account"] = c
	}
	return hecho(p, http.MethodPost, rutaSesiones+"/close-all", nil, cuerpo, func(x struct {
		Closed int    `json:"closed"`
		Note   string `json:"note"`
	}) {
		p.di("Cerradas: %d. La de esta orden sigue abierta.", x.Closed)
		if x.Note != "" {
			p.di("%s", linea(x.Note))
		}
	})
}
