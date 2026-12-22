package api

import (
	"bytes"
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
	"jighub/internal/store"
)

// Dependencias de un proyecto (docs/diseno/DEPENDENCIAS.md). La lista y el SBOM piden leer el código; los avisos de fallos,
// poder entrar cambios; descartarlos, mantener el proyecto.
//
//	GET  …/dependencies                        paquetes de los archivos de bloqueo del tronco principal
//	GET  …/dependencies/status                 hasta qué @N está calculado y con qué base de fallos
//	GET  …/dependencies/alerts                 avisos de fallos
//	POST …/dependencies/alerts/{id}/dismiss    descartar con motivo
//	POST …/dependencies/alerts/{id}/reopen     deshacer el descarte
//	GET  …/dependencies/sbom                   SPDX o CycloneDX

// depsAPIMemory: los paquetes de un proyecto en el tope y la respuesta.
const depsAPIMemory = 48 << 20

func (a *API) registerDependencies() {
	b := projectGroup + "/dependencies"
	a.handle("GET "+b, a.any(a.depsList))
	a.handle("GET "+b+"/status", a.any(a.depsStatus))
	a.handle("GET "+b+"/alerts", a.need(a.depsAlerts))
	a.handle("POST "+b+"/alerts/{id}/dismiss", a.need(a.depsDismiss))
	a.handle("POST "+b+"/alerts/{id}/reopen", a.need(a.depsReopen))
	a.handle("GET "+b+"/sbom", a.any(a.depsSBOM))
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
	Computed     bool       `json:"computed"`
	Tx           uint64     `json:"tx"`
	ComputedAt   *time.Time `json:"computed_at"`
	OmittedFiles int        `json:"omitted_files"`
	// Fallos menos graves fuera del tope de avisos. Solo si quien llama puede ver los avisos (`project.land`) y hay alguno.
	OmittedAlerts int                  `json:"omitted_alerts,omitempty"`
	Files         []depFileJSON        `json:"files"`
	Database      map[string]time.Time `json:"database"` // ecosistema y última descarga; vacía, no hay base de fallos
	Missing       []string             `json:"missing"`  // ecosistemas del proyecto sin base: no se revisan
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
		Requires: depList(p.Requires), UsedBy: depList(p.UsedBy), SinceTx: p.SinceTx}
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

func failDeps(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, deps.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "Ese aviso no existe.")
	case errors.Is(err, deps.ErrState):
		fail(w, http.StatusConflict, "conflict", "El aviso ya está así o ya no aplica.")
	case errors.Is(err, deps.ErrReason):
		fail(w, http.StatusUnprocessableEntity, "invalid", "Escribe el motivo en `reason`, de hasta 500 caracteres.")
	case errors.Is(err, deps.ErrFormat):
		fail(w, http.StatusBadRequest, "invalid_request", "`format` es spdx o cyclonedx.")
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
	list, err := a.t.Deps.Packages(r.Context(), p)
	if err != nil {
		failDeps(w, err)
		return
	}
	q := r.URL.Query()
	name, file, eco := strings.ToLower(q.Get("q")), q.Get("file"), q.Get("ecosystem")
	out := make([]depPackageJSON, 0, len(list))
	for _, x := range list {
		if (file == "" || x.Path == file) && (eco == "" || strings.EqualFold(x.Ecosystem, eco)) && (name == "" || strings.Contains(strings.ToLower(x.Name), name)) {
			out = append(out, depPackageView(x))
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
	out := depStatusJSON{Computed: st.Computed, Tx: st.Tx, OmittedFiles: st.Omitted, Files: []depFileJSON{}, Database: map[string]time.Time{}, Missing: depList(st.Missing)}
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
	if !slices.Contains([]string{deps.Open, deps.Dismissed, deps.Resolved, "all"}, state) {
		fail(w, http.StatusBadRequest, "invalid_request", "`state` es open, dismissed, resolved o all.")
		return
	}
	if !slices.Contains([]string{"", "critical", "high", "medium", "low", "unknown"}, severity) {
		fail(w, http.StatusBadRequest, "invalid_request", "`severity` es critical, high, medium, low o unknown.")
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
	out := make([]depAlertJSON, 0, len(list))
	for _, x := range list {
		sev := x.Severity
		if sev == "" {
			sev = "unknown"
		}
		if (state == "all" || x.State() == state) && (severity == "" || sev == severity) {
			out = append(out, depAlertView(x))
		}
	}
	if pg, good := paginate(w, r, out, func(x depAlertJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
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

func (a *API) depsSBOM(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = deps.SPDX
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	var out bytes.Buffer
	if err := a.t.Deps.SBOM(r.Context(), &out, p, org.Slug+"/"+p.Slug, format); err != nil {
		failDeps(w, err)
		return
	}
	_, _ = w.Write(out.Bytes())
}
