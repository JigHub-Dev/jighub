package api

// GET /api/v1/orgs/{org}/open-findings: en qué proyectos de la organización hay algo abierto de análisis (SARIF), claves
// filtradas o avisos de dependencias. Solo cuenta los proyectos donde quien llama puede entrar cambios (project.land, con el
// alcance del token): de los demás no se lee ni se dice nada. Pagina sobre los proyectos, así que una página puede salir
// vacía y traer cursor.

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxCountedFindings es hasta dónde se cuentan los resultados de una gravedad en un proyecto.
const maxCountedFindings = 1000

type orgFindingsJSON struct {
	Project  string `json:"project"`  // organización/proyecto
	Analysis int    `json:"analysis"` // resultados abiertos de los informes vigentes
	Critical int    `json:"analysis_critical"`
	High     int    `json:"analysis_high"`
	Secrets  int    `json:"secrets"` // claves abiertas, retenidas incluidas
	Alerts   int    `json:"dependency_alerts"`
	Grave    int    `json:"dependency_grave"` // críticos y altos
	// Partial: la página pasó del tope de avisos de dependencias y esos números pueden quedarse cortos.
	Partial bool `json:"partial,omitempty"`
}

func (a *API) orgOpenFindings(w http.ResponseWriter, r *http.Request, c caller) {
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	var list []store.Project
	for _, ref := range refs {
		if a.can(r.Context(), c, authz.ProjectLand, ref.Project) {
			list = append(list, ref.Project)
		}
	}
	if len(list) == 0 {
		fail(w, http.StatusForbidden, "forbidden", "Los hallazgos los ve quien puede entrar cambios, y aquí no puedes en ningún proyecto de la organización.")
		return
	}
	page, good := paginate(w, r, list, func(p store.Project) string { return p.ID.String() }, seqKey)
	if !good {
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	alerts, grave, partial := map[uuid.UUID]int{}, map[uuid.UUID]int{}, false
	if a.t.Deps != nil && len(page.Data) > 0 {
		ids := make([]uuid.UUID, len(page.Data))
		for i, p := range page.Data {
			ids[i] = p.ID
		}
		found, err := a.t.Deps.OrgAlerts(ctx, ids, "", deps.MaxOrgAlerts)
		if err != nil {
			failDeps(w, err)
			return
		}
		partial = len(found) >= deps.MaxOrgAlerts
		for _, x := range found {
			alerts[x.Project]++
			if x.Severity == "critical" || x.Severity == "high" {
				grave[x.Project]++
			}
		}
	}
	out := Page[orgFindingsJSON]{Data: []orgFindingsJSON{}, NextCursor: page.NextCursor}
	for _, p := range page.Data {
		row := orgFindingsJSON{Project: org.Slug + "/" + p.Slug, Alerts: alerts[p.ID], Grave: grave[p.ID], Partial: partial}
		if err := a.countOpenFindings(ctx, p, &row); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron contar los hallazgos.")
			return
		}
		if row.Analysis > 0 || row.Secrets > 0 || row.Alerts > 0 {
			out.Data = append(out.Data, row)
		}
	}
	ok(w, out)
}

// countOpenFindings pone en row los resultados de análisis y las claves abiertas de p.
func (a *API) countOpenFindings(ctx context.Context, p store.Project, row *orgFindingsJSON) error {
	if a.leaks != nil {
		n, err := a.d.Q.CountLeakedSecrets(ctx, p.ID)
		if err != nil {
			return err
		}
		row.Secrets = int(n.OpenCount + n.HeldCount)
	}
	if a.t.Analysis == nil {
		return nil
	}
	reports, err := a.t.Analysis.Reports(ctx, p.ID)
	if err != nil {
		return err
	}
	ids := analysis.IDs(reports, analysis.KindSARIF, analysis.IsCurrent)
	if row.Analysis, _, err = a.t.Analysis.Count(ctx, p.ID, ids, nil); err != nil || row.Analysis == 0 {
		return err
	}
	for severity, into := range map[string]*int{"critical": &row.Critical, "high": &row.High} {
		found, err := a.t.Analysis.Findings(ctx, p.ID, analysis.Filter{Reports: ids, State: analysis.Open, Severity: severity, Limit: maxCountedFindings})
		if err != nil {
			return err
		}
		*into = len(found)
	}
	return nil
}

func init() {
	docs["GET /api/v1/orgs/{org}/open-findings"] = opDoc{Tag: tAnalysis, Summary: "Proyectos con hallazgos abiertos", Perm: authz.ProjectLand, List: true,
		Resp: orgFindingsJSON{}, Query: paged(),
		Desc: "Por proyecto de la organización en el que puedes entrar cambios: resultados de análisis abiertos (y cuántos críticos y altos), claves filtradas abiertas y avisos de dependencias (y cuántos críticos o altos). Solo salen los proyectos con algo; `limit` cuenta proyectos mirados, así que una página puede venir vacía y con `next_cursor`."}
}
