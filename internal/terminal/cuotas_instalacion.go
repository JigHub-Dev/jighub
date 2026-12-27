package terminal

// Las cuotas que fija quien administra la instalación: /api/v1/instance/organizations/{org}/quotas y …/plan.

import (
	"net/http"
	"net/url"
	"strconv"
)

const soloAdministraCuotas = "\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."

var ordenCuotas = orden{ruta: "instalacion cuotas", args: "<org>", n: 1, hacer: (*peticion).instalacionCuotas,
	ayuda: "Plan, uso y límites de una organización, con las excepciones puestas." + soloAdministraCuotas}

var ordenCuotaPoner = orden{ruta: "instalacion cuotas poner", args: "<org> <recurso> <n|ilimitado>", opts: "[--nota texto]", n: 3,
	valores: []string{"nota"}, hacer: (*peticion).instalacionCuotaPoner,
	ayuda: "Fija una excepción sobre lo del plan. Recursos: members, projects, agents, tokens_per_user, storage_mb, audit_days y runs_month." +
		soloAdministraCuotas + ""}

var ordenCuotaQuitar = orden{ruta: "instalacion cuotas quitar", args: "<org> <recurso>", n: 2, hacer: (*peticion).instalacionCuotaQuitar,
	ayuda: "Quita una excepción: vuelve a valer el límite del plan." + soloAdministraCuotas + ""}

var ordenCuotaPlan = orden{ruta: "instalacion cuotas plan", args: "<org> <clave>", n: 2, hacer: (*peticion).instalacionCuotaPlan,
	ayuda: "Pone a una organización en un plan, sin cobro ni vencimiento." + soloAdministraCuotas + ""}

type cuotasDeOrg struct {
	Org       string   `json:"org"`
	Plan      string   `json:"plan"`
	Enforced  bool     `json:"enforced"`
	Plans     []string `json:"plans"`
	Resources []struct {
		Resource  string `json:"resource"`
		Used      int    `json:"used"`
		Limit     *int   `json:"limit"`
		PlanLimit *int   `json:"plan_limit"`
		OverQuota bool   `json:"over_quota"`
		Override  *struct {
			Note string `json:"note"`
		} `json:"override"`
	} `json:"resources"`
}

func cifraDeLimite(v *int) string {
	if v == nil {
		return "sin límite"
	}
	return strconv.Itoa(*v)
}

func (p *peticion) diCuotas(x cuotasDeOrg) {
	p.di("%s: plan %s", linea(x.Org), linea(x.Plan))
	for _, k := range x.Plans {
		p.di("Plan disponible: %s", linea(k))
	}
	if !x.Enforced {
		p.di("Instalación de una sola empresa: nada se limita.")
	}
	for _, r := range x.Resources {
		extra := ""
		if r.Override != nil {
			extra = p.tr(" (excepción; el plan da ") + cifraDeLimite(r.PlanLimit) + ")"
			if r.Override.Note != "" {
				extra += ": " + linea(r.Override.Note)
			}
		}
		if r.OverQuota {
			extra += p.tr(" SOBRE LA CUOTA")
		}
		p.di("%s: %d de %s%s", linea(r.Resource), r.Used, cifraDeLimite(r.Limit), extra)
	}
}

func rutaDeCuotas(org string) string {
	return "/api/v1/instance/organizations/" + url.PathEscape(org)
}

func (p *peticion) instalacionCuotas() error {
	return hecho(p, http.MethodGet, rutaDeCuotas(p.args[0])+"/quotas", nil, nil, p.diCuotas)
}

func (p *peticion) instalacionCuotaPoner() error {
	body := map[string]any{}
	if v := p.args[2]; v == "ilimitado" {
		body["unlimited"] = true
	} else {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return uso("El límite es un número de 0 en adelante, o «ilimitado».")
		}
		body["limit"] = n
	}
	if v := p.valores["nota"]; v != "" {
		body["note"] = v
	}
	return hecho(p, http.MethodPut, rutaDeCuotas(p.args[0])+"/quotas/"+url.PathEscape(p.args[1]), nil, body, p.diCuotas)
}

func (p *peticion) instalacionCuotaQuitar() error {
	return hecho(p, http.MethodDelete, rutaDeCuotas(p.args[0])+"/quotas/"+url.PathEscape(p.args[1]), nil, nil, p.diCuotas)
}

func (p *peticion) instalacionCuotaPlan() error {
	return hecho(p, http.MethodPut, rutaDeCuotas(p.args[0])+"/plan", nil, map[string]any{"plan": p.args[1]}, p.diCuotas)
}
