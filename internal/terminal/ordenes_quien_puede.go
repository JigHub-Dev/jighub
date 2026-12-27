package terminal

// «jh accesos»: quién puede qué y de dónde le viene (internal/api/informe_de_accesos.go).

import (
	"net/url"
	"strings"
)

func ordenesQuienPuede() []orden {
	return []orden{
		{ruta: "accesos organizacion", args: "<org>", opts: "[--proyecto P | --cuenta C] [--csv]", n: 1, valores: []string{"proyecto", "cuenta"}, marcas: []string{"csv"}, hacer: (*peticion).accesosOrg,
			ayuda: "Quién puede qué en la organización y de dónde le viene: rol de hoy, origen (organización, proyecto, equipo, caducidad,\nenlace, directorio), lo pendiente y las credenciales. Con --proyecto, todos los que pueden algo en él; con --cuenta, todo\nlo suyo. Solo sus dueños. Se guarda redirigiendo: jh accesos organizacion acme --csv > accesos.csv"},
		{ruta: "accesos proyecto", args: "<org/proyecto>", opts: "[--csv]", n: 1, marcas: []string{"csv"}, hacer: (*peticion).accesosProyecto,
			ayuda: "Quién puede qué en un proyecto y de dónde le viene. Solo quien lo administra."},
		{ruta: "accesos mios", opts: "[--agente A] [--csv]", valores: []string{"agente"}, marcas: []string{"csv"}, hacer: (*peticion).accesosMios,
			ayuda: "Lo que puedes tú, o con --agente uno de tus agentes, en cada organización y proyecto, y de dónde te viene."},
	}
}

type informeAccesosJSON struct {
	Public bool `json:"public"`
	Rows   []struct {
		Org         string `json:"org"`
		Project     string `json:"project"`
		Account     string `json:"account"`
		Kind        string `json:"kind"`
		Responsible string `json:"responsible"`
		Role        string `json:"role"`
		Sources     []struct {
			Kind      string `json:"kind"`
			Role      string `json:"role"`
			Team      string `json:"team"`
			ViaTeam   string `json:"via_team"`
			Directory bool   `json:"directory"`
			Joined    string `json:"joined_by_link_at"`
			ExpiresAt string `json:"expires_at"`
		} `json:"sources"`
		Notes []string `json:"notes"`
	} `json:"rows"`
	Pending []struct {
		Project   string `json:"project"`
		Role      string `json:"role"`
		Account   string `json:"account"`
		ExpiresAt string `json:"expires_at"`
	} `json:"pending"`
	Credentials []struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Account  string `json:"account"`
		LastUsed string `json:"last_used_at"`
		Pending  bool   `json:"pending_approval"`
	} `json:"credentials"`
	Truncated bool `json:"truncated"`
	Hidden    int  `json:"hidden"`
}

func dia(s string) string {
	d, _, _ := strings.Cut(s, "T")
	return d
}

func (p *peticion) accesosOrg() error {
	ruta, err := p.rutaOrg("/access-report")
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["proyecto"]; v != "" {
		q.Set("project", v)
	}
	if v := p.valores["cuenta"]; v != "" {
		q.Set("account", v)
	}
	return p.informeDeAccesos(ruta, q)
}

func (p *peticion) accesosProyecto() error {
	proyecto, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.informeDeAccesos(proyecto+"/access-report", url.Values{})
}

func (p *peticion) accesosMios() error {
	q := url.Values{}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", strings.TrimPrefix(v, "@"))
	}
	return p.informeDeAccesos("/api/v1/user/access-report", q)
}

func (p *peticion) informeDeAccesos(ruta string, q url.Values) error {
	if p.marcas["csv"] {
		q.Set("format", "csv")
		return p.bajarCortable(ruta, q, p.tr("Acótalo: un proyecto con «accesos proyecto <org/proyecto>», o una cuenta con «accesos organizacion <org> --cuenta C»."))
	}
	return leer(p, ruta, q, func(r informeAccesosJSON) {
		if r.Public {
			p.di("Proyecto público: además de estas cuentas, lo lee cualquiera.")
		}
		if len(r.Rows) == 0 {
			p.di("No hay permisos que enseñar.")
		}
		for _, x := range r.Rows {
			donde := x.Org
			if x.Project != "" {
				donde += "/" + x.Project
			}
			rol := p.enClaroRol(x.Role)
			if rol == "" {
				rol = "hoy nada"
			}
			de := []string{}
			for _, s := range x.Sources {
				t := s.Kind + " " + p.enClaroRol(s.Role)
				if s.Team != "" {
					t = "equipo " + s.Team + " " + p.enClaroRol(s.Role)
					if s.ViaTeam != "" {
						t += p.tr(" (por ") + s.ViaTeam + ")"
					}
				}
				if s.Directory {
					t += " (directorio)"
				}
				if s.Joined != "" {
					t += " (enlace)"
				}
				if s.ExpiresAt != "" {
					t += " (caduca " + dia(s.ExpiresAt) + " UTC)"
				}
				de = append(de, t)
			}
			p.di("%s", partes(linea("@"+x.Account), linea(x.Kind), linea(x.Responsible), linea(donde), linea(rol), linea(strings.Join(de, "; ")), linea(strings.Join(x.Notes, " "))))
		}
		for _, x := range r.Pending {
			quien := p.tr("enlace sin usar")
			if x.Account != "" {
				quien = "@" + x.Account + p.tr(" sin contestar")
			}
			p.di("%s", partes("pendiente", linea(quien), linea(x.Project), p.enClaroRol(x.Role), "vence "+dia(x.ExpiresAt)))
		}
		for _, x := range r.Credentials {
			uso := p.tr("sin uso anotado")
			if x.LastUsed != "" {
				uso = "usado " + dia(x.LastUsed)
			}
			espera := ""
			if x.Pending {
				espera = p.tr("espera aprobación: todavía no entra")
			}
			p.di("%s", partes("credencial", linea(x.Kind), linea(x.Name), linea(x.Account), uso, espera))
		}
		if r.Hidden > 0 {
			p.di("Hay %d más que desde aquí no se pueden abrir.", r.Hidden)
		}
		if r.Truncated {
			p.di("El informe está recortado: filtra por proyecto o por cuenta.")
		}
	})
}
