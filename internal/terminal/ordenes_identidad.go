package terminal

// «jh seguridad identidad»: el estado del SSO y de SCIM de una organización (internal/api/identidad.go).

import "strings"

func ordenesIdentidad() []orden {
	return []orden{
		{ruta: "seguridad identidad", args: "<organización>", n: 1, hacer: (*peticion).seguridadIdentidad,
			ayuda: "La conexión de inicio de sesión único (si está activa, qué caduca y qué entradas se rechazaron) y la sincronización SCIM.\nSolo dueños; el permiso org.security.read se marca."},
	}
}

func (p *peticion) seguridadIdentidad() error {
	ruta, err := p.rutaOrg("/identity")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(r struct {
		SSO *struct {
			Protocol string `json:"protocol"`
			State    string `json:"state"`
			Tested   bool   `json:"tested"`
			Required bool   `json:"required"`
			Rules    int    `json:"group_rules"`
			Groups   []struct {
				Group string `json:"group"`
				Role  string `json:"role"`
				Team  string `json:"team"`
			} `json:"rules"`
			Expiries []struct {
				What    string `json:"what"`
				At      string `json:"at"`
				Expired bool   `json:"expired"`
				Soon    bool   `json:"soon"`
			} `json:"expiries"`
			Failures []struct {
				At     string `json:"at"`
				Where  string `json:"where"`
				Reason string `json:"reason"`
				Hint   string `json:"hint"`
			} `json:"rejected_logins"`
		} `json:"sso"`
		SCIM struct {
			State       string `json:"state"`
			LastSync    string `json:"last_sync_at"`
			Active      int    `json:"active_users"`
			Deactivated int    `json:"deactivated_users"`
			Groups      int    `json:"groups"`
			Rejected    int    `json:"rejected_30d"`
			Tokens      []struct {
				Name    string `json:"name"`
				Expires string `json:"expires_at"`
				Expired bool   `json:"expired"`
			} `json:"tokens"`
		} `json:"scim"`
	}) {
		siNo := func(b bool) string {
			if b {
				return "sí"
			}
			return "no"
		}
		if r.SSO == nil {
			p.di("SSO: sin conexión.")
		} else {
			estado := "borrador"
			if r.SSO.State == "active" {
				estado = "activa"
			}
			p.di("SSO %s: %s. Probada: %s. Exigida: %s. Reglas de grupos: %d.", strings.ToUpper(linea(r.SSO.Protocol)), estado, siNo(r.SSO.Tested), siNo(r.SSO.Required), r.SSO.Rules)
			for _, g := range r.SSO.Groups {
				role, team := "", ""
				if g.Role != "" {
					role = "rol " + linea(g.Role)
				}
				if g.Team != "" {
					team = "equipo " + linea(g.Team)
				}
				p.di("%s", partes("grupo", linea(g.Group), role, team))
			}
			for _, e := range r.SSO.Expiries {
				verbo := "caduca"
				if e.Expired {
					verbo = "CADUCADO"
				} else if e.Soon {
					verbo = "caduca pronto"
				}
				p.di("%s", partes(linea(e.What), verbo, linea(e.At)))
			}
			for _, f := range r.SSO.Failures {
				p.di("%s", partes("rechazada", linea(f.At), linea(f.Where), linea(f.Reason), linea(f.Hint)))
			}
		}
		p.di("SCIM: %s. Personas activas: %d, desactivadas: %d. Equipos: %d. Rechazos en 30 días: %d.",
			p.tr(estadoSCIM[r.SCIM.State]), r.SCIM.Active, r.SCIM.Deactivated, r.SCIM.Groups, r.SCIM.Rejected)
		if r.SCIM.LastSync != "" {
			p.di("Última llamada del proveedor: %s", linea(r.SCIM.LastSync))
		}
		for _, t := range r.SCIM.Tokens {
			verbo := "vence"
			if t.Expired {
				verbo = "VENCIDO"
			}
			p.di("%s", partes("token", linea(t.Name), verbo, linea(t.Expires)))
		}
	})
}

var estadoSCIM = map[string]string{
	"off":      "sin configurar",
	"no_token": "parado, sin token vigente",
	"waiting":  "con token, el proveedor todavía no llamó",
	"in_use":   "en uso",
}
