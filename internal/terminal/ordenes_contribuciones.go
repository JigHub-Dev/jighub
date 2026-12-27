package terminal

// «jh organizacion contribuciones»: cuánto hizo cada miembro y cada agente (internal/api/contribuciones.go).

import (
	"net/url"
	"strconv"
	"strings"
)

func ordenesContribuciones() []orden {
	return []orden{
		{ruta: "organizacion contribuciones", args: "<organización>", opts: "[--dias N] [--desde AAAA-MM-DD] [--hasta AAAA-MM-DD] [--proyecto P] [--csv]",
			n: 1, valores: []string{"dias", "desde", "hasta", "proyecto"}, marcas: []string{"csv"}, hacer: (*peticion).organizacionContribuciones,
			ayuda: "Cuánto hizo cada miembro y cada agente dentro de la organización: cambios, propuestas, revisiones, issues, comentarios,\nejecuciones y tokens. Sin opciones, los últimos 7 días. Lo ve quien lee la auditoría; el permiso org.audit.read se marca.\nCon --csv, una fila por cuenta y proyecto: jh organizacion contribuciones acme --csv > contribuciones.csv"},
	}
}

type contribucionesJSON struct {
	Changes         int   `json:"changes"`
	Reverted        int   `json:"reverted"`
	ProposalsOpened int   `json:"proposals_opened"`
	ProposalsMerged int   `json:"proposals_merged"`
	Reviews         int   `json:"reviews"`
	IssuesOpened    int   `json:"issues_opened"`
	IssuesClosed    int   `json:"issues_closed"`
	Comments        int   `json:"comments"`
	Runs            int   `json:"runs"`
	Tokens          int64 `json:"tokens"`
}

func (c contribucionesJSON) String() string {
	var out []string
	for _, x := range []struct {
		n      int64
		nombre string
	}{
		{int64(c.Changes), "cambios"}, {int64(c.Reverted), "revertidos"}, {int64(c.ProposalsOpened), "propuestas abiertas"},
		{int64(c.ProposalsMerged), "propuestas unidas"}, {int64(c.Reviews), "revisiones"}, {int64(c.IssuesOpened), "issues abiertos"},
		{int64(c.IssuesClosed), "issues cerrados"}, {int64(c.Comments), "comentarios"}, {int64(c.Runs), "ejecuciones"}, {c.Tokens, "tokens"},
	} {
		if x.n > 0 {
			out = append(out, x.nombre+": "+strconv.FormatInt(x.n, 10))
		}
	}
	if len(out) == 0 {
		return "nada"
	}
	return strings.Join(out, ", ")
}

func (p *peticion) organizacionContribuciones() error {
	ruta, err := p.rutaOrg("/contributions")
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.diasOpcion(q); err != nil {
		return err
	}
	for opcion, campo := range map[string]string{"desde": "since", "hasta": "until", "proyecto": "project"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if p.marcas["csv"] {
		return p.respuestaCSV(ruta, q)
	}
	return leer(p, ruta, q, func(r struct {
		Totals   contribucionesJSON `json:"totals"`
		Accounts []struct {
			Account     string             `json:"account"`
			Kind        string             `json:"kind"`
			Responsible string             `json:"responsible"`
			Totals      contribucionesJSON `json:"totals"`
			Projects    []struct {
				Project string             `json:"project"`
				Counts  contribucionesJSON `json:"counts"`
			} `json:"projects"`
		} `json:"accounts"`
	}) {
		p.di("En total: %s", r.Totals)
		for _, a := range r.Accounts {
			quien := "@" + a.Account
			if a.Kind == "agent" {
				quien += " (agente)"
				if a.Responsible != "" {
					quien = "@" + a.Account + p.tr(" (agente de @") + a.Responsible + ")"
				}
			}
			p.di("%s: %s", linea(quien), a.Totals)
			for _, x := range a.Projects {
				p.di("  %s: %s", linea(x.Project), x.Counts)
			}
		}
	})
}
