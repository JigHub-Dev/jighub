package api

// Resumen de una conversación (issue, propuesta o discusión) hecho por el agente de quien lo pide (internal/resumen). jighub no
// llama a ningún modelo: la persona lo pide, su agente lee la conversación por aquí y publica el texto.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/resumen"
	"jighub/internal/store"
)

var summaryBases = map[string]string{
	"issue":      "/api/v1/projects/{org}/{project}/issues/{number}",
	"proposal":   "/api/v1/projects/{org}/{project}/proposals/{number}",
	"discussion": discussionsBase + "/{number}",
}

func (a *API) registerSummaries() {
	a.handle("GET /api/v1/user/summary-requests", a.need(a.summaryRequests))
	for _, kind := range []string{"issue", "proposal", "discussion"} {
		b := summaryBases[kind] + "/summary"
		a.handle("GET "+b, a.any(a.summaryRoute(kind, a.summaryGet)))
		a.handle("PUT "+b, a.need(a.summaryRoute(kind, a.summaryPut)))
		a.handle("DELETE "+b, a.need(a.summaryRoute(kind, a.summaryDelete)))
		a.handle("GET "+b+"/source", a.any(a.summaryRoute(kind, a.summarySource)))
		a.handle("POST "+b+"/request", a.need(a.summaryRoute(kind, a.summaryAsk)))
		a.handle("DELETE "+b+"/request", a.need(a.summaryRoute(kind, a.summaryUnask)))
	}
}

// summaryTarget es la conversación de la ruta, ya comprobado que quien llama la lee.
type summaryTarget struct {
	p     store.Project
	sub   conv.Subject
	title string
}

func (a *API) summaryRoute(kind string, h func(http.ResponseWriter, *http.Request, caller, summaryTarget)) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		if a.iss.Conv == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "La conversación no está disponible.")
			return
		}
		if t, good := a.summarySubject(w, r, c, kind); good {
			h(w, r, c, t)
		}
	}
}

func (a *API) summarySubject(w http.ResponseWriter, r *http.Request, c caller, kind string) (summaryTarget, bool) {
	none := summaryTarget{}
	if kind == "discussion" {
		_, p, cp, good := a.discussionsIn(w, r, c)
		if !good {
			return none, false
		}
		d, _, good := a.discussionOne(w, r, c, p)
		if !good {
			return none, false
		}
		return summaryTarget{p: p, sub: conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, title: d.Title}, true
	}
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return none, false
	}
	if kind == "proposal" {
		if a.prop.Props == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Las propuestas no están disponibles.")
			return none, false
		}
		_, pr, good := a.propFor(w, r, c)
		if !good {
			return none, false
		}
		return summaryTarget{p: p, sub: proposals.Subject(cp, pr.Number), title: pr.Title}, true
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return none, false
	}
	i, err := a.iss.Issues.Load(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return none, false
	}
	return summaryTarget{p: p, sub: issues.Subject(cp, n), title: i.Title}, true
}

func (a *API) summaries() *resumen.Service { return resumen.New(a.d.Q, a.iss.Conv) }

// sponsorOf es la persona que responde por el actor si es un agente; nil si es una persona o el agente es de una organización.
func (a *API) sponsorOf(ctx context.Context, actor authz.Actor) *uuid.UUID {
	if actor.Kind != "agent" {
		return nil
	}
	u, err := a.d.Q.GetUser(ctx, actor.ID)
	if err != nil {
		return nil
	}
	return u.ResponsibleUserID
}

// summaryOwner es la persona a cuyo nombre queda una petición: quien llama, o quien responde por su agente.
func (a *API) summaryOwner(ctx context.Context, actor authz.Actor) uuid.UUID {
	if s := a.sponsorOf(ctx, actor); s != nil {
		return *s
	}
	return actor.ID
}

func failSummary(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, resumen.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, resumen.ErrOutrun):
		failConflict(w, "conflict", err)
	case errors.Is(err, resumen.ErrBody), errors.Is(err, resumen.ErrReadAt):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

type summaryJSON struct {
	Agent       string    `json:"agent"`
	Responsible string    `json:"responsible,omitempty"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
	// UpTo es hasta cuándo llega lo resumido y NewComments, cuántos comentarios llegaron después.
	UpTo        time.Time `json:"up_to"`
	NewComments int       `json:"new_comments"`
	Edited      bool      `json:"edited,omitempty"`
	// Withdrawn: se borró u ocultó algo de lo resumido y ya no hay texto; hay que rehacerlo.
	Withdrawn bool `json:"withdrawn,omitempty"`
}

type summaryStateJSON struct {
	Summary   *summaryJSON `json:"summary"`
	Requested bool         `json:"requested"` // quien llama (o la persona de su agente) espera uno
}

func summaryView(s *resumen.Summary) *summaryJSON {
	if s == nil {
		return nil
	}
	return &summaryJSON{Agent: s.Agent, Responsible: s.Responsible, Body: s.Body, CreatedAt: s.CreatedAt, UpTo: s.UpTo,
		NewComments: s.New, Edited: s.Edited, Withdrawn: s.Withdrawn}
}

func (a *API) summaryGet(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	s, err := a.summaries().Get(r.Context(), t.sub)
	if err != nil {
		failSummary(w, err)
		return
	}
	out := summaryStateJSON{Summary: summaryView(s)}
	if !c.actor.IsAnonymous() {
		if out.Requested, err = a.summaries().Requested(r.Context(), t.sub, a.summaryOwner(r.Context(), c.actor)); err != nil {
			failSummary(w, err)
			return
		}
	}
	ok(w, out)
}

type summaryCommentJSON struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent,omitempty"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	Reply     bool      `json:"reply,omitempty"` // responde al hilo que abre el comentario anterior sin esta marca
}

type summarySourceJSON struct {
	Title string `json:"title"`
	// Description y ReadAt van solo en la primera página. ReadAt es lo que hay que devolver al publicar.
	Description *summaryCommentJSON  `json:"description,omitempty"`
	ReadAt      *time.Time           `json:"read_at,omitempty"`
	Comments    []summaryCommentJSON `json:"comments"`
	NextCursor  string               `json:"next_cursor,omitempty"`
}

func summaryComment(cm conv.Comment, reply bool) summaryCommentJSON {
	return summaryCommentJSON{ID: cm.ID.String(), Author: cm.Author.Name, Agent: kindOf(cm.Author.Kind) == "agent", Body: cm.Raw, CreatedAt: cm.CreatedAt, Reply: reply}
}

// summarySource es la conversación entera, por páginas, sin lo oculto ni lo pendiente: lo que ve un anónimo.
func (a *API) summarySource(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	now := time.Now().UTC()
	after, err := commentCursor(cursor)
	var plan conv.Plan
	if err == nil {
		plan, err = a.iss.Conv.PlanComments(r.Context(), t.sub, after, limit)
	}
	if err != nil {
		failPage(w, err)
		return
	}
	if r, good = a.talkSized(w, r, plan.Bytes, plan.Rows); !good {
		return
	}
	out := summarySourceJSON{Title: t.title, Comments: []summaryCommentJSON{}}
	if after == nil {
		d, err := a.iss.Conv.Description(r.Context(), t.sub)
		if err != nil {
			failPage(w, err)
			return
		}
		if d.Hidden == nil && !d.Deleted && d.Raw != "" {
			j := summaryComment(d, false)
			out.Description = &j
		}
		out.ReadAt = &now
	}
	list, err := a.iss.Conv.ReadComments(r.Context(), t.sub, conv.Viewer{}, plan)
	if err != nil {
		failPage(w, err)
		return
	}
	for _, x := range list {
		if cm := x.Comment; cm.Hidden == nil && !cm.Deleted && !cm.Pending {
			out.Comments = append(out.Comments, summaryComment(cm, x.Reply))
		}
	}
	if plan.Next != "" {
		out.NextCursor = encodeCursor(plan.Next)
	}
	ok(w, out)
}

// summaryAllowed comprueba que quien llama puede pedir o publicar el resumen de t.
func (a *API) summaryAllowed(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) bool {
	if a.can(r.Context(), c, authz.ProjectComment, t.p) &&
		a.summaries().Allowed(r.Context(), a.d.Authz, c.actor, t.p, t.sub, a.sponsorOf(r.Context(), c.actor)) {
		return true
	}
	a.deny(w, r, c, authz.ProjectComment, "project", t.p.Slug)
	return false
}

type summaryIn struct {
	Body   string    `json:"body"`
	ReadAt time.Time `json:"read_at"`
}

func (a *API) summaryPut(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.summaryAllowed(w, r, c, t) {
		return
	}
	if c.actor.Kind != "agent" {
		fail(w, http.StatusForbidden, "forbidden", "El resumen lo escribe un agente: pídelo con POST …/summary/request y que lo haga el tuyo.")
		return
	}
	var in summaryIn
	if !readStrict(w, r, &in) {
		return
	}
	s, err := a.summaries().Publish(r.Context(), t.sub, resumen.Input{Agent: c.actor.ID, Responsible: a.sponsorOf(r.Context(), c.actor), Body: in.Body, ReadAt: in.ReadAt})
	if err != nil {
		failSummary(w, err)
		return
	}
	a.auditProject(r, c, t.p, audit.ConversationSummarized, t.sub.Kind, t.sub.Key)
	ok(w, summaryStateJSON{Summary: summaryView(s)})
}

func (a *API) summaryDelete(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	s, err := a.summaries().Get(r.Context(), t.sub)
	if err == nil && s == nil {
		err = resumen.ErrNotFound
	}
	if err != nil {
		failSummary(w, err)
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, t.p) || !resumen.CanRemove(r.Context(), a.d.Authz, c.actor, t.p, s, a.sponsorOf(r.Context(), c.actor)) {
		a.deny(w, r, c, authz.ProjectComment, "project", t.p.Slug)
		return
	}
	if err := a.summaries().Delete(r.Context(), t.sub); err != nil {
		failSummary(w, err)
		return
	}
	a.auditProject(r, c, t.p, audit.ConversationSummaryDeleted, t.sub.Kind, t.sub.Key)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) summaryAsk(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.summaryAllowed(w, r, c, t) {
		return
	}
	if err := a.summaries().Request(r.Context(), t.sub, a.summaryOwner(r.Context(), c.actor)); err != nil {
		failSummary(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) summaryUnask(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectComment, t.p) {
		a.deny(w, r, c, authz.ProjectComment, "project", t.p.Slug)
		return
	}
	if _, err := a.summaries().Cancel(r.Context(), t.sub, a.summaryOwner(r.Context(), c.actor)); err != nil {
		failSummary(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type summaryRequestJSON struct {
	Project     string    `json:"project"` // org/proyecto
	Kind        string    `json:"kind"`    // issue, proposal o discussion
	Number      int       `json:"number"`
	RequestedAt time.Time `json:"requested_at"`
}

// summaryCursor apunta a una petición: su orden es el de la consulta.
func summaryCursor(q store.ListSummaryRequestsRow) string {
	return strings.Join([]string{q.CreatedAt.Time.UTC().Format(time.RFC3339Nano), q.ProjectID.String(), q.SubjectKind, q.SubjectKey}, "|")
}

// summaryAfter pone en p desde dónde seguir; sin cursor, desde el principio.
func summaryAfter(cursor string, p *store.ListSummaryRequestsParams) bool {
	if cursor == "" {
		p.AfterAt = pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
		return true
	}
	part := strings.SplitN(cursor, "|", 4)
	if len(part) != 4 {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, part[0])
	if err != nil {
		return false
	}
	p.AfterAt = pgtype.Timestamptz{Time: at, Valid: true}
	p.AfterProject, err = uuid.Parse(part[1])
	p.AfterKind, p.AfterKey = part[2], part[3]
	return err == nil
}

// summaryRequests son los resúmenes que espera quien llama o, si es un agente, la persona que responde por él.
func (a *API) summaryRequests(w http.ResponseWriter, r *http.Request, c caller) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	query := store.ListSummaryRequestsParams{UserID: a.summaryOwner(r.Context(), c.actor), MaxRows: 200}
	if !summaryAfter(cursor, &query) {
		fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
		return
	}
	pg := Page[summaryRequestJSON]{Data: []summaryRequestJSON{}}
	reads := map[uuid.UUID]bool{} // cada proyecto se decide una vez
	last := ""                    // cursor de la última entregada
	for {
		rows, err := a.d.Q.ListSummaryRequests(r.Context(), query)
		if err != nil {
			failSummary(w, err)
			return
		}
		for _, q := range rows {
			query.AfterAt, query.AfterProject, query.AfterKind, query.AfterKey = q.CreatedAt, q.ProjectID, q.SubjectKind, q.SubjectKey
			may, known := reads[q.ProjectID]
			if !known {
				p, err := a.d.Q.GetProjectByID(r.Context(), q.ProjectID)
				may = err == nil && a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p))
				reads[q.ProjectID] = may
			}
			n, err := strconv.Atoi(q.SubjectKey)
			if !may || err != nil {
				continue
			}
			if len(pg.Data) == limit { // hay al menos una más
				next := encodeCursor(last)
				pg.NextCursor = &next
				setNextLink(w, r, next)
				ok(w, pg)
				return
			}
			pg.Data = append(pg.Data, summaryRequestJSON{Project: q.Org + "/" + q.Project, Kind: q.SubjectKind, Number: n, RequestedAt: q.CreatedAt.Time})
			last = summaryCursor(q)
		}
		if len(rows) < int(query.MaxRows) {
			ok(w, pg)
			return
		}
	}
}
