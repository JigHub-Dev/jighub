package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Dependencias de un proyecto (docs/diseno/DEPENDENCIAS.md). La lista y el SBOM piden leer el código; los avisos de fallos,
// poder entrar cambios; descartarlos, mantener el proyecto.
//
//	GET  …/dependencies                        paquetes de los archivos de bloqueo del tronco principal (declared=true: dónde se piden)
//	GET  …/dependencies/status                 hasta qué @N está calculado y con qué base de fallos
//	GET  …/dependencies/alerts                 avisos de fallos
//	GET  …/dependencies/alerts/{id}            un aviso
//	POST …/dependencies/alerts/{id}/dismiss    descartar con motivo
//	POST …/dependencies/alerts/{id}/reopen     deshacer el descarte
//	GET  …/dependencies/sbom                   SPDX o CycloneDX (?change=@N o ?release=: a ese @N; dependencias_sbom.go)
//	GET  …/dependencies/review                 qué cambian una propuesta o un @N (dependencias_revision.go)
//	GET  …/dependencies/dependents             qué otros proyectos tienen lo que este publica (dependencias_dependientes.go)
//	GET  /api/v1/orgs/{org}/dependency-alerts  los avisos abiertos de toda la organización (dependencias_org.go)
//	GET  /api/v1/orgs/{org}/dependency-usage   dónde se usa un paquete en la organización (dependencias_uso.go)
//	GET  /api/v1/orgs/{org}/dependency-map     quién usa a quién, orden de entrada y versiones distintas (dependencias_mapa.go)

// depsAPIMemory: los paquetes de un proyecto en el tope y la respuesta.
const depsAPIMemory = 48 << 20

func (a *API) registerDependencies() {
	b := projectGroup + "/dependencies"
	a.handle("GET "+b, a.any(a.depsList))
	a.handle("GET "+b+"/status", a.any(a.depsStatus))
	a.handle("GET "+b+"/alerts", a.need(a.depsAlerts))
	a.handle("GET "+b+"/alerts/{id}", a.need(a.depsAlert))
	a.handle("POST "+b+"/alerts/{id}/dismiss", a.need(a.depsDismiss))
	a.handle("POST "+b+"/alerts/{id}/reopen", a.need(a.depsReopen))
	a.handle("GET "+b+"/sbom", a.any(a.depsSBOM))
	a.handle("GET /api/v1/orgs/{org}/dependency-alerts", a.need(a.orgDepsAlerts))
	a.handle("GET /api/v1/orgs/{org}/dependency-map", a.need(a.orgDepsMap))
	a.handle("GET /api/v1/orgs/{org}/dependency-usage", a.need(a.orgDepsUsage))
	a.handle("GET "+b+"/review", a.need(a.depsReview))
	a.handle("GET "+b+"/dependents", a.need(a.depsDependents))
}

type depPackageJSON struct {
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	File      string   `json:"file"`
	Direct    *bool    `json:"direct"` // null: el formato no lo dice
	Dev       *bool    `json:"dev"`    // null: el formato no lo dice
	Requires  []string `json:"requires"`
	UsedBy    []string `json:"used_by"`
	SinceTx   uint64   `json:"since_tx"`
	License   string   `json:"license"` // la que escribe el archivo de bloqueo; vacía si no la dice
	// Solo con declared=true: los manifiestos que lo piden. Con version vacía no está en ningún archivo de bloqueo leído.
	Declared []depDeclarationJSON `json:"declared,omitempty"`
}

type depDeclarationJSON struct {
	Manifest string `json:"manifest"`
	Spec     string `json:"spec"` // lo que pide, tal como está escrito; vacío si no dice versión
	Dev      bool   `json:"dev"`
}

type depFileJSON struct {
	Path        string `json:"path"`
	Ecosystem   string `json:"ecosystem"`
	Tx          uint64 `json:"tx"`
	Packages    int    `json:"packages"`
	Truncated   bool   `json:"truncated"`
	Error       string `json:"error,omitempty"`
	KnowsDirect bool   `json:"knows_direct"`
	KnowsDev    bool   `json:"knows_dev"`
}

type depStatusJSON struct {
	Computed   bool       `json:"computed"`
	Tx         uint64     `json:"tx"`
	ComputedAt *time.Time `json:"computed_at"`
	// El proyecto está archivado: ya no se recalcula. `database` es la base con la que se comparó, no la de hoy.
	Archived     bool `json:"archived"`
	OmittedFiles int  `json:"omitted_files"`
	// Fallos menos graves fuera del tope de avisos. Solo si quien llama puede ver los avisos (`project.land`) y hay alguno.
	OmittedAlerts int                  `json:"omitted_alerts,omitempty"`
	Files         []depFileJSON        `json:"files"`
	Database      map[string]time.Time `json:"database"` // ecosistema y descarga con la que se revisa (archivado: se revisó); vacía, sin base
	Missing       []string             `json:"missing"`  // ecosistemas sin revisar: sin base de menos de 48 h; en un archivado, nunca comparados
}

type depDismissalJSON struct {
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason"`
}

type depAlertJSON struct {
	ID          string            `json:"id"`
	State       string            `json:"state"` // open | dismissed | resolved
	Ecosystem   string            `json:"ecosystem"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	VulnID      string            `json:"vuln_id"`
	Aliases     []string          `json:"aliases"`
	Summary     string            `json:"summary"`
	Severity    string            `json:"severity"`   // critical | high | medium | low, o vacío sin clasificar
	FixedIn     string            `json:"fixed_in"`   // la menor que arregla este fallo; vacío: sin arreglo publicado
	UpgradeTo   string            `json:"upgrade_to"` // solo abiertos: la mayor fixed_in de los abiertos de ese paquete y versión
	ClosesAll   bool              `json:"upgrade_closes_all"`
	URL         string            `json:"url"`
	SinceTx     uint64            `json:"since_tx"`
	FirstSeenAt time.Time         `json:"first_seen_at"`
	Direct      *bool             `json:"direct"` // null: ningún formato lo aclara
	Dev         *bool             `json:"dev"`    // solo de desarrollo; null: no consta
	Files       []string          `json:"files"`
	Via         []string          `json:"via"` // de una dependencia directa hasta el paquete, en el primer archivo
	Dismissed   *depDismissalJSON `json:"dismissed"`
	ResolvedAt  *time.Time        `json:"resolved_at"`
}

type depDismissIn struct {
	Reason string `json:"reason"`
}

func depList(s []string) []string { return append([]string{}, s...) }

func depPackageView(p deps.Package) depPackageJSON {
	return depPackageJSON{Ecosystem: p.Ecosystem, Name: p.Name, Version: p.Version, File: p.Path, Direct: p.Direct, Dev: p.Dev,
		Requires: depList(p.Requires), UsedBy: depList(p.UsedBy), SinceTx: p.SinceTx, License: p.License}
}

// depPackageKey es la clave del cursor: nombres y rutas pueden pasar de lo que un cursor admite.
func depPackageKey(p depPackageJSON) string {
	sum := sha256.Sum256([]byte(p.Ecosystem + "\x00" + p.Name + "\x00" + p.Version + "\x00" + p.File))
	return hex.EncodeToString(sum[:16])
}

func depAlertView(x deps.Alert) depAlertJSON {
	out := depAlertJSON{ID: x.ID.String(), State: x.State(), Ecosystem: x.Ecosystem, Name: x.Name, Version: x.Version, VulnID: x.VulnID,
		Aliases: depList(x.Aliases), Summary: x.Summary, Severity: x.Severity, FixedIn: x.FixedIn, UpgradeTo: x.UpgradeTo, ClosesAll: x.ClosesAll, URL: x.URL, SinceTx: x.SinceTx,
		FirstSeenAt: x.FirstSeen, Direct: x.Direct, Dev: x.Dev, Files: depList(x.Paths), Via: depList(x.Via), ResolvedAt: x.ResolvedAt}
	if d := x.Dismissed; d != nil {
		out.Dismissed = &depDismissalJSON{At: d.At, By: d.By, Reason: d.Reason}
	}
	return out
}

// depsProject resuelve el proyecto de la ruta y, si act no es la lectura, exige ese permiso.
func (a *API) depsProject(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (org store.Organization, p store.Project, good bool) {
	org, p, _, good = a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if act != authz.ProjectRead && !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.Slug)
		return org, p, false
	}
	if a.t.Deps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return org, p, false
	}
	return org, p, true
}

// depSeverities son las gravedades por las que se filtran los avisos.
var depSeverities = []string{"critical", "high", "medium", "low", "unknown"}

func failDeps(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, deps.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "Ese aviso no existe.")
	case errors.Is(err, deps.ErrState):
		fail(w, http.StatusConflict, "conflict", "El aviso ya está así o ya no aplica. Vuelve a pedir los avisos para ver su estado.")
	case errors.Is(err, deps.ErrReason):
		fail(w, http.StatusUnprocessableEntity, "invalid", "Escribe el motivo en `reason`, de hasta 500 caracteres.")
	case errors.Is(err, deps.ErrFormat):
		failChoice(w, http.StatusBadRequest, "invalid_request", "format", []string{deps.SPDX, deps.CycloneDX})
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) depsList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	pkgs, err := a.t.Deps.Packages(r.Context(), p)
	if err != nil {
		failDeps(w, err)
		return
	}
	q := r.URL.Query()
	var declared []deps.Declared
	if q.Get("declared") == "true" && a.t.JD != nil {
		var partial bool
		if declared, partial, err = a.t.Deps.Manifests(rls.WithOrg(r.Context(), p.OrgID), a.t.JD, p); err != nil {
			failDeps(w, err)
			return
		}
		if partial {
			w.Header().Set("Jighub-Partial", "manifests")
		}
	}
	name, file, eco, license := strings.ToLower(q.Get("q")), q.Get("file"), q.Get("ecosystem"), strings.ToLower(q.Get("license"))
	list := deps.Join(pkgs, declared)
	out := make([]depPackageJSON, 0, len(list))
	for _, x := range list {
		if (file == "" || x.DeclaredIn(file)) && (eco == "" || strings.EqualFold(x.Ecosystem, eco)) && (name == "" || strings.Contains(strings.ToLower(x.Name), name)) &&
			(license == "" || license == "unknown" && x.License == "" || strings.Contains(strings.ToLower(x.License), license)) {
			view := depPackageView(x.Package)
			for _, d := range x.Declared {
				view.Declared = append(view.Declared, depDeclarationJSON{Manifest: d.Manifest, Spec: d.Spec, Dev: d.Dev})
			}
			out = append(out, view)
		}
	}
	if pg, good := paginate(w, r, out, depPackageKey, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) depsStatus(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	st, err := a.t.Deps.Status(r.Context(), p)
	if err != nil {
		failDeps(w, err)
		return
	}
	out := depStatusJSON{Computed: st.Computed, Tx: st.Tx, Archived: st.Archived, OmittedFiles: st.Omitted, Files: []depFileJSON{}, Database: map[string]time.Time{}, Missing: depList(st.Missing)}
	if a.can(r.Context(), c, authz.ProjectLand, p) {
		out.OmittedAlerts = st.AlertsOmitted
	}
	if !st.ComputedAt.IsZero() {
		out.ComputedAt = &st.ComputedAt
	}
	for eco, at := range st.Database {
		out.Database[eco] = at
	}
	for _, f := range st.Files {
		out.Files = append(out.Files, depFileJSON{Path: f.Path, Ecosystem: f.Ecosystem, Tx: f.Tx, Packages: f.Packages, Truncated: f.Truncated,
			Error: f.Error, KnowsDirect: f.KnowsDirect, KnowsDev: f.KnowsDev})
	}
	ok(w, out)
}

func (a *API) depsAlerts(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	q := r.URL.Query()
	state, severity := q.Get("state"), q.Get("severity")
	if state == "" {
		state = deps.Open
	}
	if !knownChoice(w, http.StatusBadRequest, "invalid_request", "state", state, []string{deps.Open, deps.Dismissed, deps.Resolved, "all"}) ||
		!knownChoice(w, http.StatusBadRequest, "invalid_request", "severity", severity, depSeverities) {
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	list, err := a.t.Deps.Alerts(r.Context(), p)
	if err != nil {
		failDeps(w, err)
		return
	}
	file := q.Get("file")
	out := make([]depAlertJSON, 0, len(list))
	for _, x := range list {
		sev := x.Severity
		if sev == "" {
			sev = "unknown"
		}
		if (state == "all" || x.State() == state) && (severity == "" || sev == severity) && (file == "" || slices.Contains(x.Paths, file)) {
			out = append(out, depAlertView(x))
		}
	}
	if pg, good := paginate(w, r, out, func(x depAlertJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) depsAlert(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failDeps(w, deps.ErrNotFound)
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	// Se leen todos: upgrade_to sale de los demás avisos abiertos del mismo paquete.
	list, err := a.t.Deps.Alerts(r.Context(), p)
	if err != nil {
		failDeps(w, err)
		return
	}
	for _, x := range list {
		if x.ID == id {
			ok(w, depAlertView(x))
			return
		}
	}
	failDeps(w, deps.ErrNotFound)
}

func (a *API) depsDismiss(w http.ResponseWriter, r *http.Request, c caller) {
	var in depDismissIn
	a.depsTriage(w, r, c, func(p store.Project, id uuid.UUID) error {
		return a.t.Deps.Dismiss(r.Context(), p, id, c.actor, in.Reason, c.ip)
	}, &in)
}

func (a *API) depsReopen(w http.ResponseWriter, r *http.Request, c caller) {
	a.depsTriage(w, r, c, func(p store.Project, id uuid.UUID) error {
		return a.t.Deps.Reopen(r.Context(), p, id, c.actor, c.ip)
	}, nil)
}

// depsTriage comprueba el permiso antes de leer el cuerpo (body nil: la ruta no lleva).
func (a *API) depsTriage(w http.ResponseWriter, r *http.Request, c caller, do func(store.Project, uuid.UUID) error, body any) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failDeps(w, deps.ErrNotFound)
		return
	}
	if body != nil && !readStrict(w, r, body) {
		return
	}
	if err := do(p, id); err != nil {
		failDeps(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
