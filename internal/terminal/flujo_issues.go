package terminal

// El flujo de issues de un proyecto (GET /stats/issue-flow).

import (
	"net/url"
	"strconv"
	"time"
)

type flujoEspera struct {
	Count  int64  `json:"count"`
	Median *int64 `json:"median_seconds"`
	P90    *int64 `json:"p90_seconds"`
}

func (p *peticion) esperaDeFlujo(que string, e flujoEspera) {
	if e.Median == nil || e.P90 == nil {
		p.di("%s: sin datos.", que)
		return
	}
	d := func(s int64) string { return (time.Duration(s) * time.Second).String() }
	p.di("%s: mediana %s, p90 %s (de %d).", que, d(*e.Median), d(*e.P90), e.Count)
}

func (p *peticion) estadisticasIssues() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || (n != 7 && n != 30 && n != 90) {
			return uso("--dias es 7, 30 o 90.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return leer(p, base+"/stats/issue-flow", q, func(x struct {
		Days   int   `json:"days"`
		Opened int64 `json:"opened"`
		Closed struct {
			Total      int64 `json:"total"`
			Resolved   int64 `json:"resolved"`
			NotPlanned int64 `json:"not_planned"`
			Duplicate  int64 `json:"duplicate"`
			ByChange   int64 `json:"by_change"`
			ByPeople   int64 `json:"by_people"`
			ByAgents   int64 `json:"by_agents"`
		} `json:"closed"`
		Reopened   int64 `json:"reopened"`
		Unanswered int64 `json:"unanswered"`
		Open       struct {
			Total      int64 `json:"total"`
			Unassigned int64 `json:"unassigned"`
			Under7     int64 `json:"under_7_days"`
			Under30    int64 `json:"from_7_to_30_days"`
			Under90    int64 `json:"from_30_to_90_days"`
			Over90     int64 `json:"over_90_days"`
		} `json:"open"`
		ToClose    flujoEspera `json:"time_to_close"`
		ToResponse flujoEspera `json:"time_to_first_response"`
		Closers    []struct {
			Name     string `json:"name"`
			Agent    bool   `json:"agent"`
			Closed   int64  `json:"closed"`
			Resolved int64  `json:"resolved"`
		} `json:"closers"`
		Weeks []struct {
			Week   string `json:"week"`
			Opened int64  `json:"opened"`
			Closed int64  `json:"closed"`
		} `json:"weeks"`
	}) {
		c, o := x.Closed, x.Open
		p.di("Últimos %d días: %d abiertos y %d cerrados (%d resueltos, %d descartados, %d duplicados). Reaperturas: %d.",
			x.Days, x.Opened, c.Total, c.Resolved, c.NotPlanned, c.Duplicate, x.Reopened)
		p.di("Cerrados por un cambio: %d. Por personas: %d. Por agentes: %d.", c.ByChange, c.ByPeople, c.ByAgents)
		p.di("Abiertos ahora: %d (%d sin responsable); %d de menos de 7 días, %d de 7 a 30, %d de 30 a 90 y %d de más de 90.",
			o.Total, o.Unassigned, o.Under7, o.Under30, o.Under90, o.Over90)
		p.di("De lo abierto en el periodo, sin respuesta: %d.", x.Unanswered)
		p.esperaDeFlujo(p.tr("De abierto a resuelto"), x.ToClose)
		p.esperaDeFlujo(p.tr("Hasta la primera respuesta"), x.ToResponse)
		if len(x.Closers) > 0 {
			p.di("Quién cerró más:")
			for _, f := range x.Closers {
				quien := linea(f.Name)
				if f.Agent {
					quien += " (agente)"
				}
				p.di("  %s: %d (%d resueltos)", quien, f.Closed, f.Resolved)
			}
		}
		if len(x.Weeks) > 0 {
			p.di("Por semanas (abiertos/cerrados):")
			for _, w := range x.Weeks {
				p.di("  %s: %d/%d", linea(w.Week), w.Opened, w.Closed)
			}
		}
	})
}
