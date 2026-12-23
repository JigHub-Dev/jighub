package api

// «Avisarme» (internal/relwatch) y los reportes de seguridad privados (internal/secreports) por la API. Los registra
// SetCommunity. Los reportes piden `project.security_reports`, que no lo incluye ningún otro permiso; no hay herramientas MCP
// para ellos: un agente no lee un fallo sin publicar.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/purgados"
	"jighub/internal/relwatch"
	"jighub/internal/secreports"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func (a *API) registerAvisos() {
	const b = "/api/v1/projects/{org}/{project}"
	a.registerMyWatches() // avisos_mios.go
	a.handle("GET "+b+"/release-watch", a.need(a.relWatchGet))
	a.handle("PUT "+b+"/release-watch", a.need(a.relWatchPut))
	a.handle("GET /api/v1/user/release-watches", a.need(a.myReleaseWatches))
	a.handle("GET "+b+"/code-watch", a.need(a.codeWatchList))
	a.handle("POST "+b+"/code-watch", a.need(a.codeWatchAdd))
	a.handle("DELETE "+b+"/code-watch/{id}", a.need(a.codeWatchDelete))
	a.handle("GET "+b+"/path-watch", a.need(a.pathWatchGet))
	a.handle("PUT "+b+"/path-watch", a.need(a.pathWatchPut))
	a.handle("GET "+b+"/security-reports", a.any(a.secList))
	a.handle("POST "+b+"/security-reports", a.need(a.secCreate))
	a.handle("GET "+b+"/security-reports/{id}", a.any(a.secGet))
	a.handle("DELETE "+b+"/security-reports/{id}", a.need(a.secDelete))
	a.handle("POST "+b+"/security-reports/{id}/messages", a.need(a.secReply))
	a.handle("POST "+b+"/security-reports/{id}/state", a.need(a.secState))
	a.handle("POST "+b+"/security-reports/{id}/publish", a.need(a.secPublish))
	a.handle("POST "+b+"/security-reports/{id}/withdraw", a.need(a.secWithdraw))
}

// avisosFor lee el proyecto; false: ya respondió.
func (a *API) avisosFor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	if a.com.Pool == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return store.Organization{}, store.Project{}, false
	}
	org, p, _, good := a.projectFor(w, r, c)
	return org, p, good
}

func (a *API) avisosFail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid secreports.Invalid
	var limit secreports.Limit
	switch {
	case errors.Is(err, secreports.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, secreports.ErrState):
		failConflict(w, "conflict", err)
	case errors.As(err, &invalid):
		fail(w, http.StatusUnprocessableEntity, "invalid", invalid.Error())
	case errors.As(err, &limit):
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		fail(w, http.StatusTooManyRequests, "rate_limited", limit.Error())
	case errors.Is(err, relwatch.ErrLimit):
		failCapped(w, http.StatusTooManyRequests, "rate_limited", err)
	default:
		slog.ErrorContext(r.Context(), "api: avisos", "ruta", r.Pattern, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// ---------- Avisarme ----------

type movableMarkerJSON struct {
	Name     string `json:"name"`
	Tx       uint64 `json:"tx"`
	Watching bool   `json:"watching"`
}

type releaseWatchJSON struct {
	Releases bool                `json:"releases"`
	Markers  []movableMarkerJSON `json:"markers"` // los marcadores móviles que hay, y si vigilas cada uno
}

type releaseWatchIn struct {
	Releases bool     `json:"releases"`
	Markers  []string `json:"markers"` // nombres de marcadores móviles o patrones (entorno-*)
}

// watcher es la persona que llama, con act sobre el proyecto; false: ya respondió.
func (a *API) watcher(w http.ResponseWriter, r *http.Request, c caller, p store.Project, act authz.Action) bool {
	if !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.ID.String())
		return false
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Los avisos son de personas: un agente aguarda con wait_for (MCP) o «jh esperar evento», y lee los eventos por la API.")
		return false
	}
	return true
}

func (a *API) relWatches() *relwatch.Service { return relwatch.New(a.com.Pool, a.d.Q, a.com.Jig) }

func (a *API) relWatchState(w http.ResponseWriter, r *http.Request, c caller, p store.Project) {
	svc := a.relWatches()
	on, watched, err := svc.Get(r.Context(), p.ID, c.actor.ID)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	_, now, err := svc.Current(r.Context(), p)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	out := releaseWatchJSON{Releases: on, Markers: []movableMarkerJSON{}}
	for name, tx := range now {
		out.Markers = append(out.Markers, movableMarkerJSON{Name: name, Tx: tx, Watching: watched[name]})
	}
	for name := range watched { // los patrones: van con tx 0, para que un PUT con lo vigilado los conserve
		if _, listed := now[name]; !listed {
			out.Markers = append(out.Markers, movableMarkerJSON{Name: name, Watching: true})
		}
	}
	slices.SortFunc(out.Markers, func(x, y movableMarkerJSON) int {
		if x.Name < y.Name {
			return -1
		}
		return 1
	})
	ok(w, out)
}

func (a *API) relWatchGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectRead) {
		return
	}
	a.relWatchState(w, r, c, p)
}

func (a *API) relWatchPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectComment) {
		return
	}
	var in releaseWatchIn
	if !readJSON(w, r, &in) {
		return
	}
	svc := a.relWatches()
	var all, movable map[string]uint64
	var watched map[string]bool
	if len(in.Markers) > 0 {
		var err error
		if _, watched, err = svc.Get(r.Context(), p.ID, c.actor.ID); err == nil {
			all, movable, err = svc.Current(r.Context(), p)
		}
		if err != nil {
			a.avisosFail(w, r, err)
			return
		}
	}
	want, unknown := relwatch.Want(in.Markers, movable, watched)
	if len(unknown) > 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", relwatch.BadName(unknown[0]))
		return
	}
	if err := svc.Set(r.Context(), p.ID, c.actor.ID, in.Releases, want); err != nil {
		a.avisosFail(w, r, err)
		return
	}
	if len(in.Markers) > 0 {
		if err := svc.Prime(r.Context(), p.ID, c.actor.ID, all); err != nil { // lo hará la siguiente pasada
			slog.WarnContext(r.Context(), "api: avisos, patrón", "proyecto", p.ID, "error", err)
		}
	}
	a.relWatchState(w, r, c, p)
}

// ---------- reportes de seguridad ----------

type advisoryJSON struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Affected string `json:"affected,omitempty"`
	Credit   string `json:"credit,omitempty"`
	FixedTx  int64  `json:"fixed_tx,omitempty"`
}

type secMessageJSON struct {
	Author     string    `json:"author"`
	Maintainer bool      `json:"maintainer"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// securityReportJSON: con private falso solo van id, state, advisory y published_at.
type securityReportJSON struct {
	ID          string           `json:"id"`
	State       string           `json:"state"` // abierto | aceptado | descartado | publicado
	Private     bool             `json:"private"`
	Reporter    string           `json:"reporter,omitempty"`
	Title       string           `json:"title,omitempty"`
	Body        string           `json:"body,omitempty"`
	Affected    string           `json:"affected,omitempty"`
	Credit      bool             `json:"credit,omitempty"`
	StateNote   string           `json:"state_note,omitempty"`
	Advisory    *advisoryJSON    `json:"advisory,omitempty"`
	CreatedAt   time.Time        `json:"created_at,omitzero"`
	UpdatedAt   time.Time        `json:"updated_at,omitzero"`
	PublishedAt time.Time        `json:"published_at,omitzero"`
	Messages    []secMessageJSON `json:"messages,omitempty"`
}

type securityReportIn struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Affected string `json:"affected"`
	Credit   bool   `json:"credit"` // que te nombren en el aviso
}

type securityStateIn struct {
	State string `json:"state"`
	Note  string `json:"note"`
	Spam  bool   `json:"spam,omitempty"` // al descartarlo: cuenta en los cupos de quien lo envió; solo personas
}

type securityPublishIn struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Affected string `json:"affected"`
	FixedTx  int64  `json:"fixed_tx"`
	Credit   bool   `json:"credit"`
}

func secJSON(r secreports.Report) securityReportJSON {
	out := securityReportJSON{ID: r.ID.String(), State: r.State, Private: r.Private, Reporter: r.Reporter, Title: r.Title, Body: r.Body,
		Affected: r.Affected, Credit: r.Credit, StateNote: r.StateNote, CreatedAt: r.Created, UpdatedAt: r.Updated, PublishedAt: r.Published}
	if ad := r.Advisory; ad.Title != "" {
		out.Advisory = &advisoryJSON{Title: ad.Title, Body: ad.Body, Affected: ad.Affected, Credit: ad.Credit, FixedTx: ad.FixedTx}
	}
	return out
}

// secWho es quién mira: sin el permiso de reportes, nadie (solo se ven los avisos publicados). Mantener lo decide el rol de la
// persona, ya acotada por lo que su token permite en este proyecto.
func (a *API) secWho(ctx context.Context, c caller, p store.Project) (secreports.Who, error) {
	if c.actor.IsAnonymous() || !a.can(ctx, c, authz.ProjectSecurityReports, p) {
		return secreports.Who{}, nil
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return secreports.Who{}, err
	}
	role, err := a.d.Authz.ProjectRole(ctx, c.actor, authz.ProjectRes(p))
	if err != nil {
		return secreports.Who{}, err
	}
	return secreports.Who{ID: u.ID, Name: u.Handle, Maintainer: role.AtLeast(authz.RoleMaintainer)}, nil
}

type secCall struct {
	org store.Organization
	p   store.Project
	who secreports.Who
	id  uuid.UUID
}

func (s secCall) full() string { return s.org.Slug + "/" + s.p.Slug }

// secOpen prepara una petición de reportes; write pide el permiso, withID lee {id}. false: ya respondió.
func (a *API) secOpen(w http.ResponseWriter, r *http.Request, c caller, write, withID bool) (s secCall, good bool) {
	w.Header().Set("Cache-Control", "no-store")
	if s.org, s.p, good = a.avisosFor(w, r, c); !good {
		return s, false
	}
	if write && !a.can(r.Context(), c, authz.ProjectSecurityReports, s.p) {
		a.deny(w, r, c, authz.ProjectSecurityReports, "project", s.p.ID.String())
		return s, false
	}
	var err error
	if s.who, err = a.secWho(r.Context(), c, s.p); err != nil {
		a.avisosFail(w, r, err)
		return s, false
	}
	if withID {
		if s.id, err = uuid.Parse(r.PathValue("id")); err != nil {
			a.avisosFail(w, r, secreports.ErrNotFound)
			return s, false
		}
	}
	return s, true
}

// SetPurged conecta la lista de lo eliminado: un reporte borrado por la API tampoco vuelve al restaurar.
func (a *API) SetPurged(l *purgados.List) { a.purged = l }

func (a *API) secReports() *secreports.Service {
	r := secreports.New(a.com.Pool)
	r.Purged = a.purged
	return r
}

func (a *API) secMaintainers(r *http.Request, p store.Project) []uuid.UUID {
	ids, err := secreports.Maintainers(r.Context(), a.d.Q, a.d.Authz, p)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: reportes, quién mantiene", "error", err)
	}
	return ids
}

// secNotify: un fallo al avisar no deshace lo ya guardado.
func (a *API) secNotify(r *http.Request, s secCall, targets []uuid.UUID, what string) {
	if err := secreports.Notify(r.Context(), a.d.Q, s.p, s.full(), s.id, s.who.ID, targets, what); err != nil {
		slog.ErrorContext(r.Context(), "api: reportes, aviso", "error", err)
	}
}

// secAudit anota quién hizo qué, sin nada de lo escrito.
func (a *API) secAudit(r *http.Request, c caller, s secCall, action, state string) {
	detail := map[string]any{"proyecto": s.p.Slug}
	if state != "" {
		detail["estado"] = state
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &s.org.ID, Action: action, ResourceKind: "security_report", ResourceID: s.id.String(),
		IP: c.ip, Detail: detail}.By(c.actor))
}

// secReturn responde con el reporte como lo ve quien llama.
func (a *API) secReturn(w http.ResponseWriter, r *http.Request, s secCall, status int) {
	report, msgs, err := a.secReports().Get(r.Context(), s.p.ID, s.id, s.who)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	out := secJSON(report)
	for _, m := range msgs {
		out.Messages = append(out.Messages, secMessageJSON{Author: m.Author, Maintainer: m.Maintainer, Body: m.Body, CreatedAt: m.Created})
	}
	if status == http.StatusCreated {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	ok(w, out)
}

func (a *API) secList(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, false, false)
	if !good {
		return
	}
	rows, err := a.secReports().List(r.Context(), s.p.ID, s.who)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	out := make([]securityReportJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, secJSON(row))
	}
	if pg, good := paginate(w, r, out, func(j securityReportJSON) string { return j.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) secGet(w http.ResponseWriter, r *http.Request, c caller) {
	if s, good := a.secOpen(w, r, c, false, true); good {
		a.secReturn(w, r, s, http.StatusOK)
	}
}

func (a *API) secCreate(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, false)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, s.p, community.ActComment); !good {
		return
	}
	var in securityReportIn
	if !readJSON(w, r, &in) {
		return
	}
	id, err := a.secReports().Create(r.Context(), s.p.ID, s.who, secreports.Input{Title: in.Title, Body: in.Body, Affected: in.Affected, Credit: in.Credit})
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	s.id = id
	a.secNotify(r, s, a.secMaintainers(r, s.p), secreports.NoticeNew)
	a.secReturn(w, r, s, http.StatusCreated)
}

func (a *API) secReply(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, true)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, s.p, community.ActComment); !good {
		return
	}
	var in textIn
	if !readJSON(w, r, &in) {
		return
	}
	report, err := a.secReports().Reply(r.Context(), s.p.ID, s.id, s.who, in.Body)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	if report.ReporterID == s.who.ID {
		a.secNotify(r, s, a.secMaintainers(r, s.p), secreports.NoticeMessage)
	} else {
		a.secNotify(r, s, secreports.Reporter(report), secreports.NoticeReply)
	}
	a.secReturn(w, r, s, http.StatusOK)
}

func (a *API) secState(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, true)
	var in securityStateIn
	if !good || !readJSON(w, r, &in) {
		return
	}
	report, err := a.secReports().SetState(r.Context(), s.p.ID, s.id, s.who, in.State, in.Note)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	a.secAudit(r, c, s, audit.SecurityReportState, report.State)
	a.secNotify(r, s, secreports.Reporter(report), secreports.NoticeState)
	spam := report.State == secreports.Dismissed && in.Spam && c.actor.Kind != "agent" && report.ReporterID != s.who.ID
	if a.com.Com != nil && (spam || report.State == secreports.Open) { // reabrirlo quita la marca
		if err := a.com.Com.SetSecurityReportSpam(r.Context(), report.ReporterID, s.p.ID, s.id, spam, &s.who.ID); err != nil {
			slog.Error("no se pudo anotar el spam de un reporte de seguridad", "reporte", s.id, "error", err)
		}
	}
	a.secReturn(w, r, s, http.StatusOK)
}

func (a *API) secPublish(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, true)
	var in securityPublishIn
	if !good || !readJSON(w, r, &in) {
		return
	}
	ad := secreports.Advisory{Title: in.Title, Body: in.Body, Affected: in.Affected, FixedTx: in.FixedTx}
	report, err := a.secReports().Publish(r.Context(), s.p.ID, s.id, s.who, ad, in.Credit)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	a.secAudit(r, c, s, audit.SecurityReportState, report.State)
	a.secNotify(r, s, secreports.Reporter(report), secreports.NoticePublish)
	a.secReturn(w, r, s, http.StatusOK)
}

func (a *API) secWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, true)
	if !good {
		return
	}
	report, err := a.secReports().Withdraw(r.Context(), s.p.ID, s.id, s.who)
	if err != nil {
		a.avisosFail(w, r, err)
		return
	}
	a.secAudit(r, c, s, audit.SecurityReportState, report.State)
	a.secReturn(w, r, s, http.StatusOK)
}

func (a *API) secDelete(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.secOpen(w, r, c, true, true)
	if !good {
		return
	}
	if err := a.secReports().Delete(r.Context(), s.p.ID, s.id, s.who); err != nil {
		a.avisosFail(w, r, err)
		return
	}
	a.secAudit(r, c, s, audit.SecurityReportDeleted, "")
	w.WriteHeader(http.StatusNoContent)
}
