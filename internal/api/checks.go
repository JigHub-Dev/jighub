package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// maxCheckBody es lo más que pesa un reporte: con todos los campos al máximo y escapados en JSON quedan unos 11 KiB.
const maxCheckBody = 16 << 10

// API de estados de CI: /api/v1/projects/{org}/{project}/changes/{tx}/checks. Una CI externa reporta el resultado de sus
// comprobaciones sobre un @N con `project.checks`; leer es `project.read`. Los reporta una cuenta (persona o agente) con rol de
// contribuidor en el proyecto. No bloquea nada: en jig se une primero y se prueba después.

// CheckTools son los servicios de la API de checks; se conectan con SetChecks porque nacen después que la API.
type CheckTools struct {
	Checks *checks.Service
}

// SetChecks registra las rutas de checks.
func (a *API) SetChecks(t CheckTools) {
	a.checks = t
	b := "/api/v1/projects/{org}/{project}/changes/{tx}/checks"
	a.handle("GET "+b, a.any(a.checkList))
	a.handle("POST "+b, a.need(a.checkReport))
	a.handle("GET "+b+"/{name}/history", a.any(a.checkHistory))
}

type checkIn struct {
	Name    string `json:"name"`
	State   string `json:"state"` // pending | success | failure | error
	Summary string `json:"summary,omitempty"`
	URL     string `json:"url,omitempty"`
}

type checkJSON struct {
	Name       string       `json:"name"`
	State      string       `json:"state"` // pending | success | failure | error
	Summary    string       `json:"summary"`
	URL        string       `json:"url,omitempty"`
	ReportedBy assigneeJSON `json:"reported_by"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
	// WebURL es la ficha del cambio, donde se ven sus checks (url es la que mandó quien reporta); va al reportar.
	WebURL string `json:"web_url,omitempty"`
}

// checkEntryJSON es un reporte del historial de un check.
type checkEntryJSON struct {
	ID         string    `json:"id"`
	State      string    `json:"state"` // pending | success | failure | error
	Summary    string    `json:"summary"`
	URL        string    `json:"url,omitempty"`
	ReportedBy string    `json:"reported_by"`
	At         time.Time `json:"at"`
}

// checkSummaryJSON cuenta los checks de un cambio; failure incluye los que terminaron en error.
type checkSummaryJSON struct {
	Total   int `json:"total"`
	Success int `json:"success"`
	Failure int `json:"failure"`
	Pending int `json:"pending"`
}

func checkView(c checks.Check) checkJSON {
	return checkJSON{Name: c.Name, State: c.State, Summary: c.Summary, URL: c.URL,
		ReportedBy: assigneeJSON{Handle: c.ReportedBy.Name, Kind: kindOf(c.ReportedBy.Kind)}, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
}

func (a *API) failCheck(w http.ResponseWriter, err error) {
	var full *quota.Exceeded
	switch {
	case errors.As(err, &full):
		failQuota(w, full, full.Error())
	case errors.Is(err, checks.ErrNoLand):
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
	case errors.Is(err, checks.ErrLimit):
		failConflict(w, "limit", err)
	case checks.IsUserError(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// checkSight son los checks que ve quien llama: los reservados, con project.land (con token, además en su alcance).
func (a *API) checkSight(ctx context.Context, c caller, p store.Project) checks.Sight {
	return checks.Sight(a.can(ctx, c, authz.ProjectLand, p))
}

func (a *API) checkList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	list, err := a.checks.Checks.List(r.Context(), p.ID, tx, a.checkSight(r.Context(), c, p))
	if err != nil {
		a.failCheck(w, err)
		return
	}
	out := make([]checkJSON, len(list))
	for i, ck := range list {
		out[i] = checkView(ck)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name }) // el cursor compara bytes, no la intercalación de la base
	if pg, good := paginate(w, r, out, func(c checkJSON) string { return c.Name }, ascKey); good {
		ok(w, pg)
	}
}

// checkHistory lista los reportes guardados de un check (checks.MaxHistory como mucho), del primero al último. El nombre puede llevar «/» (ci/build): va escapado (%2F).
func (a *API) checkHistory(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	ck, err := a.checks.Checks.Get(r.Context(), p.ID, tx, r.PathValue("name"), a.checkSight(r.Context(), c, p))
	if errors.Is(err, checks.ErrNoCheck) {
		fail(w, http.StatusNotFound, "not_found", "Ese cambio no tiene un check con ese nombre.")
		return
	} else if err != nil {
		a.failCheck(w, err)
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var after *uuid.UUID
	if cursor != "" {
		id, err := uuid.Parse(cursor)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		after = &id
	}
	list, err := a.checks.Checks.History(r.Context(), ck, after, limit+1) // uno de más: dice si sigue
	if errors.Is(err, checks.ErrCursor) {
		fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
		return
	} else if err != nil {
		a.failCheck(w, err)
		return
	}
	pg := Page[checkEntryJSON]{Data: []checkEntryJSON{}}
	for i, e := range list {
		if i == limit {
			next := encodeCursor(pg.Data[i-1].ID)
			pg.NextCursor = &next
			setNextLink(w, r, next)
			break
		}
		pg.Data = append(pg.Data, checkEntryJSON{ID: e.ID.String(), State: e.State, Summary: e.Summary, URL: e.URL, ReportedBy: e.ReportedBy, At: e.At})
	}
	ok(w, pg)
}

func (a *API) checkReport(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectChecks, p) {
		a.deny(w, r, c, authz.ProjectChecks, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	var in checkIn
	if !readBody(w, r, &in, bodyRules{max: maxCheckBody,
		tooBig: "El reporte pasa de 16 KiB: acorta el resumen y no mandes la salida de la CI (enlázala en `url`)."}) {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	who := c.convActor()
	ck, changed, err := a.checks.Checks.Report(r.Context(), p, tx, checks.Actor{Kind: who.Kind, ID: who.UserID, Name: who.Name}, checks.Input{Name: in.Name, State: in.State, Summary: in.Summary, URL: in.URL})
	if err != nil {
		a.failCheck(w, err)
		return
	}
	if changed {
		a.checkAudit(r.Context(), c, p, tx, ck)
	}
	out := checkView(ck)
	out.WebURL = a.projectBase(r.PathValue("org"), p.Slug) + "/cambio/" + strconv.FormatUint(tx, 10)
	ok(w, out)
}
