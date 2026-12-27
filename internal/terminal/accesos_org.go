package terminal

// «jh accesos tokens»: lo que alcanza una organización y quitarle a uno el acceso (internal/api/accesos_org.go).

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesAccesosOrg() []orden {
	return []orden{
		{ruta: "accesos tokens", args: "<org>", opts: "[--cuenta C] [--solo personas|agentes] [--pendientes]", n: 1, valores: []string{"cuenta", "solo"}, marcas: []string{"pendientes"}, hacer: (*peticion).accesosTokens,
			ayuda: "Tokens, sesiones y políticas de CI que alcanzan la organización, con su id. Solo quien es dueño; marca org.access.review."},
		{ruta: "accesos aprobar-token", args: "<org> <id>", n: 2, hacer: (*peticion).accesosAprobarToken,
			ayuda: "Deja entrar en la organización a un token, sesión o política de CI que espera aprobación («accesos tokens --pendientes»). Lo hace una persona."},
		{ruta: "accesos quitar-token", args: "<org> <id>", n: 2, hacer: (*peticion).accesosQuitarToken,
			ayuda: "Quita a un acceso de «accesos tokens» el acceso a la organización. En las demás sigue igual y no se deshace. Lo hace una persona.\nLo ya entregado a jig no se corta por organización: a un agente se le corta entero; a una persona le caduca solo en 5 minutos como mucho."},
	}
}

type accesoOrgJSON struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Account     string   `json:"account"`
	Name        string   `json:"name"`
	CreatedAt   string   `json:"created_at"`
	LastUsedAt  string   `json:"last_used_at"`
	ExpiresAt   string   `json:"expires_at"`
	Permissions []string `json:"permissions"`
	AllProjects bool     `json:"all_projects"`
	Projects    []string `json:"projects"`
	Pending     bool     `json:"pending_approval"`
}

func (p *peticion) accesosTokens() error {
	ruta, err := p.rutaOrg("/token-access")
	if err != nil {
		return err
	}
	q := url.Values{}
	if c := strings.TrimSpace(p.valores["cuenta"]); c != "" {
		q.Set("account", c)
	}
	switch p.valores["solo"] {
	case "":
	case "personas":
		q.Set("kind", "person")
	case "agentes":
		q.Set("kind", "agent")
	default:
		return uso("--solo es personas o agentes.")
	}
	if p.marcas["pendientes"] {
		q.Set("pending", "true")
	}
	return leer(p, ruta, q, func(r struct {
		Data      []accesoOrgJSON `json:"data"`
		Truncated bool            `json:"truncated"`
		MaxRole   string          `json:"agent_max_role"`
	}) {
		if r.MaxRole != "" {
			p.di("Los agentes llegan aquí como mucho al rol %s.", p.enClaroRol(r.MaxRole))
		}
		if len(r.Data) == 0 {
			p.di("Ningún acceso vivo alcanza la organización.")
		}
		for _, x := range r.Data {
			llega := p.tr("todos sus proyectos aquí")
			if !x.AllProjects {
				llega = strings.Join(x.Projects, ", ")
			}
			visto, vence := p.tr("sin usar"), ""
			if x.LastUsedAt != "" {
				visto = "usado " + dia(x.LastUsedAt)
			}
			if x.ExpiresAt != "" {
				vence = "vence " + dia(x.ExpiresAt)
			}
			espera := ""
			if x.Pending {
				espera = p.tr("ESPERA APROBACIÓN")
			}
			p.di("%s", partes(linea(x.ID), "@"+linea(x.Account), linea(x.Kind), linea(x.Name), linea(llega), "dado "+dia(x.CreatedAt), visto, vence, espera))
			if len(x.Permissions) > 0 {
				p.di("  %s", linea(strings.Join(x.Permissions, ", ")))
			}
		}
		if r.Truncated {
			p.di("Hay más: filtra con --cuenta.")
		}
	})
}

func (p *peticion) accesosQuitarToken() error {
	ruta, err := p.rutaOrg("/token-access")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/"+url.PathEscape(p.args[1]), nil, nil, func(struct{}) {
		p.di("Quitado: ese acceso ya no entra en la organización.")
	})
}

func (p *peticion) accesosAprobarToken() error {
	ruta, err := p.rutaOrg("/token-access")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/"+url.PathEscape(p.args[1])+"/approve", nil, nil, func(struct{}) {
		p.di("Aprobado: ese acceso ya entra en la organización.")
	})
}
