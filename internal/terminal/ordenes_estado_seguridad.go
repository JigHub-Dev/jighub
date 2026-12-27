package terminal

// «jh seguridad resumen»: el resumen de cumplimiento de una organización (internal/api/estado_seguridad.go).

import (
	"strconv"
	"strings"
)

func ordenesEstadoSeguridad() []orden {
	return []orden{
		{ruta: "seguridad resumen", args: "<organización>", n: 1, hacer: (*peticion).seguridadResumen,
			ayuda: "Quién no tiene dos pasos ni passkey, qué tokens y aplicaciones llegan escribiendo sin lista de proyectos y qué agentes\nno tienen responsable activo. Solo dueños; el permiso org.security.read se marca."},
	}
}

var motivoDeAgente = map[string]string{
	"no_responsible":         "sin responsable",
	"responsible_disabled":   "responsable desactivado",
	"responsible_not_member": "responsable fuera de la organización",
}

func (p *peticion) seguridadResumen() error {
	ruta, err := p.rutaOrg("/security-summary")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(r struct {
		Requires  bool     `json:"requires_strong_auth"`
		OwnDomain bool     `json:"requires_verified_domain"`
		OffDomain []string `json:"members_outside_domain"`
		People    int      `json:"people"`
		Without   []struct {
			Account string `json:"account"`
			Role    string `json:"role"`
		} `json:"without_strong_auth"`
		Unconfirmed []string `json:"unconfirmed"`
		Agents      []struct {
			Account     string `json:"account"`
			Responsible string `json:"responsible"`
			Reason      string `json:"reason"`
		} `json:"agents_without_responsible"`
		Broad []struct {
			Kind        string   `json:"kind"`
			Account     string   `json:"account"`
			Name        string   `json:"name"`
			Tokens      int      `json:"tokens"`
			Apps        int      `json:"apps"`
			Permissions []string `json:"permissions"`
		} `json:"broad_access"`
	}) {
		exige := "no"
		if r.Requires {
			exige = "sí"
		}
		p.di("Personas: %d. Exige dos pasos o passkey: %s. Sin ninguno: %d.", r.People, exige, len(r.Without))
		for _, x := range r.Without {
			p.di("%s", partes(p.tr("sin segundo paso"), linea("@"+x.Account), p.enClaroRol(x.Role)))
		}
		if r.OwnDomain || len(r.OffDomain) > 0 {
			limita := "no"
			if r.OwnDomain {
				limita = "sí"
			}
			p.di("%s", partes(p.tr("Miembros solo de sus dominios: ")+limita, p.tr("sin correo de esos dominios: ")+linea(strings.Join(r.OffDomain, ", "))))
		}
		if len(r.Unconfirmed) > 0 {
			p.di("Sin confirmar (sumadas sin invitación): %s", linea(strings.Join(r.Unconfirmed, ", ")))
		}
		for _, x := range r.Agents {
			motivo := p.tr(motivoDeAgente[x.Reason])
			if motivo == "" {
				motivo = x.Reason
			}
			p.di("%s", partes("agente", linea("@"+x.Account), linea(motivo), linea(x.Responsible)))
		}
		for _, x := range r.Broad {
			quien := p.tr("aplicación instalada")
			if x.Account != "" {
				quien = "@" + x.Account
			}
			p.di("%s", partes("acceso amplio", linea(quien), linea(x.Name), linea(cuantos(x.Tokens, x.Apps)), linea(strings.Join(x.Permissions, ", "))))
		}
		if len(r.Agents) == 0 && len(r.Broad) == 0 {
			p.di("Ni agentes sin responsable ni accesos amplios.")
		}
	})
}

func cuantos(tokens, apps int) string {
	var out []string
	if tokens > 0 {
		out = append(out, "tokens: "+strconv.Itoa(tokens))
	}
	if apps > 0 {
		out = append(out, "aplicaciones: "+strconv.Itoa(apps))
	}
	return strings.Join(out, ", ")
}
