package mcpsrv

// Las cuotas y la medición de las organizaciones, para quien opera la instalación:
// /api/v1/instance/organizations/{org}/quotas, …/plan y /api/v1/instance/metering.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceQuotaTools(srv *mcp.Server, s *session) {
	add(srv, "instance_quotas", "Cuotas de una organización", "Plan, uso y límites de una organización, con las excepciones puestas. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceQuotas)
	if !s.d.SingleCompany {
		add(srv, "set_instance_quota", "Fijar o quitar una excepción de cuota", "Excepción al plan de una organización (limit, unlimited o remove). Bajar no borra: frena lo nuevo. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceQuota)
		add(srv, "set_instance_org_plan", "Cambiar el plan de una organización", "Pone a una organización en un plan (ver instance_quotas). Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceOrgPlan)
	}
	add(srv, "instance_metering", "Medición de uso por mes", "Uso de cada organización en un mes; queda en la auditoría. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceMetering)
}

type instanceQuotasIn struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
}

type setInstanceQuotaIn struct {
	Org       string `json:"org" jsonschema:"organización (nombre corto)"`
	Resource  string `json:"resource" jsonschema:"members, projects, agents, tokens_per_user, storage_mb, audit_days o runs_month"`
	Limit     *int   `json:"limit,omitempty" jsonschema:"de 0 en adelante; storage_mb va en MB"`
	Unlimited bool   `json:"unlimited,omitempty" jsonschema:"true: sin límite"`
	Remove    bool   `json:"remove,omitempty" jsonschema:"true: quita la excepción y vuelve a valer lo del plan"`
	Note      string `json:"note,omitempty" jsonschema:"por qué, queda junto a la excepción"`
}

type setInstanceOrgPlanIn struct {
	Org  string `json:"org" jsonschema:"organización (nombre corto)"`
	Plan string `json:"plan" jsonschema:"clave del plan, como la da instance_quotas"`
}

type instanceMeteringIn struct {
	Month string `json:"month,omitempty" jsonschema:"AAAA-MM en UTC; sin él, el mes en curso"`
}

type instanceQuotaOut struct {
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

func instanceOrgPath(org string) (string, error) {
	if !isOrgName(org) || org != strings.TrimSpace(org) {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	return "/api/v1/instance/organizations/" + url.PathEscape(org), nil
}

func quotaNumber(v *int) string {
	if v == nil {
		return "sin límite"
	}
	return strconv.Itoa(*v)
}

func quotaText(ctx context.Context, x instanceQuotaOut) string {
	t := newText(ctx, textInput{})
	t.line("%s: plan %s. Planes: %s.", x.Org, x.Plan, strings.Join(x.Plans, ", "))
	if !x.Enforced {
		t.line("Instalación de una sola empresa: nada se limita y no se puede fijar nada.")
	}
	for _, r := range x.Resources {
		extra := ""
		if r.Override != nil {
			extra = " (excepción; el plan da " + quotaNumber(r.PlanLimit) + ")"
			if r.Override.Note != "" {
				extra += " nota: " + r.Override.Note
			}
		}
		if r.OverQuota {
			extra += " SOBRE LA CUOTA"
		}
		t.line("%s: %d de %s%s", r.Resource, r.Used, quotaNumber(r.Limit), extra)
	}
	return t.finish()
}

func (s *session) instanceQuotas(ctx context.Context, in instanceQuotasIn) (string, error) {
	path, err := instanceOrgPath(in.Org)
	if err != nil {
		return "", err
	}
	var out instanceQuotaOut
	if err := s.get(ctx, path+"/quotas", &out); err != nil {
		return "", err
	}
	return quotaText(ctx, out), nil
}

func (s *session) setInstanceQuota(ctx context.Context, in setInstanceQuotaIn) (string, error) {
	path, err := instanceOrgPath(in.Org)
	if err != nil {
		return "", err
	}
	chosen := 0
	for _, set := range []bool{in.Limit != nil, in.Unlimited, in.Remove} {
		if set {
			chosen++
		}
	}
	if chosen != 1 {
		return "", errors.New("di una de tres: limit, unlimited o remove")
	}
	if in.Resource == "" || in.Resource == "." || in.Resource == ".." || strings.ContainsAny(in.Resource, "/?#%") {
		return "", errors.New("«resource» es members, projects, agents, tokens_per_user, storage_mb, audit_days o runs_month")
	}
	path += "/quotas/" + url.PathEscape(in.Resource)
	var out instanceQuotaOut
	if in.Remove {
		err = s.call(ctx, http.MethodDelete, path, nil, &out)
	} else {
		body := map[string]any{}
		if in.Limit != nil {
			body["limit"] = *in.Limit
		} else {
			body["unlimited"] = true
		}
		if in.Note != "" {
			body["note"] = in.Note
		}
		err = s.call(ctx, http.MethodPut, path, body, &out)
	}
	if err != nil {
		return "", err
	}
	return quotaText(ctx, out), nil
}

func (s *session) setInstanceOrgPlan(ctx context.Context, in setInstanceOrgPlanIn) (string, error) {
	path, err := instanceOrgPath(in.Org)
	if err != nil {
		return "", err
	}
	var out instanceQuotaOut
	if err := s.call(ctx, http.MethodPut, path+"/plan", map[string]string{"plan": in.Plan}, &out); err != nil {
		return "", err
	}
	return quotaText(ctx, out), nil
}

// instanceMeteringRows es cuántas organizaciones caben en una respuesta; el archivo entero se saca con jh.
const instanceMeteringRows = 200

func (s *session) instanceMetering(ctx context.Context, in instanceMeteringIn) (string, error) {
	path := "/api/v1/instance/metering"
	if in.Month != "" {
		path += "?" + url.Values{"month": {in.Month}}.Encode()
	}
	var out struct {
		Month         string `json:"month"`
		Complete      bool   `json:"complete"`
		Organizations []struct {
			Slug     string `json:"organization"`
			Plan     string `json:"plan"`
			Days     int    `json:"days_measured"`
			Members  int    `json:"members_peak"`
			Agents   int    `json:"agents_peak"`
			Projects int    `json:"projects_peak"`
			Storage  int64  `json:"storage_bytes_peak"`
			Average  int64  `json:"storage_bytes_average"`
			Runs     int    `json:"task_runs"`
		} `json:"organizations"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	state := "en curso"
	if out.Complete {
		state = "terminado"
	}
	t.line("Mes %s (%s). De cada organización: máximos del mes.", out.Month, state)
	for i, o := range out.Organizations {
		if i == instanceMeteringRows {
			t.line("… y %d organizaciones más; el archivo entero sale con «jh instalacion medicion --csv si».", len(out.Organizations)-i)
			break
		}
		t.line("%s: plan %s, %d días medidos, miembros %d, agentes %d, proyectos %d, espacio %d bytes (medio %d), ejecuciones %d",
			o.Slug, o.Plan, o.Days, o.Members, o.Agents, o.Projects, o.Storage, o.Average, o.Runs)
	}
	return t.finish(), nil
}
