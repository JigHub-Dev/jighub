package api

// El estado de seguridad de un proyecto y el de una organización (internal/estadoseg, docs/diseno/ESTADO-DE-SEGURIDAD.md).
// El del proyecto lo pide quien lo lee: la política siempre; avisos, hallazgos y claves solo si además puede entrar cambios
// (project.land, con el alcance del token), que es lo que ya piden esas tres listas. El de la organización solo trae los
// proyectos en los que puede entrar cambios: de los demás no se lee ni se cuenta nada. Con `format=csv` sale lo mismo en
// CSV, y el de la organización entero, sin paginar.

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/estadoseg"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func (a *API) registerSecurityOverview() {
	a.handle("GET "+projectGroup+"/security-overview", a.any(a.securityOverview))
	a.handle("GET /api/v1/orgs/{org}/security-overview", a.need(a.orgSecurityOverview))
}

func (a *API) securityReader() estadoseg.Reader {
	return estadoseg.Reader{Q: a.d.Q, Secrets: a.leaks != nil, Deps: a.t.Deps, Analysis: a.t.Analysis, Community: a.com.Com}
}

// securityProfile es el proyecto `perfil` de la organización, de donde se hereda SECURITY.md, si quien llama lo puede leer.
func (a *API) securityProfile(ctx context.Context, c caller, org store.Organization) *estadoseg.Profile {
	p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: community.ProfileProject})
	if err != nil || p.JigdDoubtMs != nil || !a.can(ctx, c, authz.ProjectRead, p) {
		return nil
	}
	return &estadoseg.Profile{ID: p.ID, Name: org.Slug + "/" + p.Slug}
}

// writeSecurityCSV manda las filas como archivo.
func writeSecurityCSV(w http.ResponseWriter, r *http.Request, name string, rows []estadoseg.ProjectSecurity) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="seguridad-`+name+`.csv"`)
	if err := estadoseg.WriteCSV(w, rows); err != nil {
		slog.WarnContext(r.Context(), "api: estado de seguridad en CSV", "error", err)
	}
}

func (a *API) securityOverview(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	asCSV, good := pulseAsCSV(w, r.URL.Query().Get("format"))
	if !good {
		return
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	target := estadoseg.Target{ID: p.ID, Name: org.Slug + "/" + p.Slug, Detail: a.can(ctx, c, authz.ProjectLand, p)}
	list, err := a.securityReader().Read(ctx, []estadoseg.Target{target}, a.securityProfile(ctx, c, org))
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el estado de seguridad.")
		return
	}
	w.Header().Set("Cache-Control", "no-store") // dice qué está sin arreglar
	if asCSV {
		writeSecurityCSV(w, r, org.Slug+"-"+p.Slug, list)
		return
	}
	ok(w, list[0])
}

func (a *API) orgSecurityOverview(w http.ResponseWriter, r *http.Request, c caller) {
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	var targets []estadoseg.Target
	for _, ref := range refs {
		if a.can(r.Context(), c, authz.ProjectLand, ref.Project) {
			targets = append(targets, estadoseg.Target{ID: ref.Project.ID, Name: org.Slug + "/" + ref.Project.Slug, Detail: true})
		}
	}
	if len(targets) == 0 {
		fail(w, http.StatusForbidden, "forbidden", "El estado de seguridad lo ve quien puede entrar cambios, y aquí no puedes en ningún proyecto de la organización.")
		return
	}
	asCSV, good := pulseAsCSV(w, r.URL.Query().Get("format"))
	if !good {
		return
	}
	page := Page[estadoseg.Target]{Data: targets}
	if !asCSV {
		if page, good = paginate(w, r, targets, func(t estadoseg.Target) string { return t.ID.String() }, seqKey); !good {
			return
		}
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	rows, err := a.securityReader().Read(ctx, page.Data, a.securityProfile(ctx, c, org))
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el estado de seguridad.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if asCSV {
		writeSecurityCSV(w, r, org.Slug, rows)
		return
	}
	ok(w, Page[estadoseg.ProjectSecurity]{Data: rows, NextCursor: page.NextCursor})
}

func init() {
	docs["GET "+projectGroup+"/security-overview"] = opDoc{Tag: tProys, Summary: "Estado de seguridad de un proyecto", Public: true, Perm: authz.ProjectRead,
		Resp:  estadoseg.ProjectSecurity{},
		Query: []Param{{Name: "format", In: "query", Type: "string", Desc: "`json` (por defecto) o `csv`."}},
		Desc:  "Avisos de dependencias abiertos y hallazgos de seguridad abiertos (SARIF vigente) por gravedad, claves abiertas y retenidas, y si hay `SECURITY.md` (propio o heredado del proyecto `perfil`). La política la ve quien lee el proyecto; lo demás pide además `project.land`, y sin él `detail` es false y esos campos van en null. Sin `security_analyzed`, cero hallazgos no quiere decir nada. Lo mismo cero avisos con `dependencies_checked` en false, o cero claves con `secrets.detecting` en false."}
	docs["GET /api/v1/orgs/{org}/security-overview"] = opDoc{Tag: tOrgs, Summary: "Estado de seguridad de los proyectos de la organización", Perm: authz.ProjectLand, List: true,
		Resp: estadoseg.ProjectSecurity{}, Query: paged(Param{Name: "format", In: "query", Type: "string", Desc: "`json` (por defecto) o `csv`, con todos los proyectos y sin paginar."}),
		Desc: "Lo mismo que `security-overview` de un proyecto, para cada proyecto sin archivar de la organización en el que puedes entrar cambios. De los demás no sale nada ni se cuenta."}
}
