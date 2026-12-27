package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Recados (docs/diseno/RECADOS.md): una persona le cambia el rumbo a un agente que está trabajando. Mandarlos, verlos y
// retirarlos es de personas (errandPerson); recibirlos y acusar, del agente, en sus propias rutas. Cualquier respuesta a un
// agente con recados esperando lo dice en la cabecera Jighub-Errands: así se entera sin preguntar aparte.

const (
	// AgentHeader es el nombre con que trabaja quien hace la petición con el token de una persona (JIG_AGENT).
	AgentHeader = "Jighub-Agent"
	// ErrandsHeader dice cuántos recados le esperan al agente que pide.
	ErrandsHeader = "Jighub-Errands"

	errandInboxRoute = "/api/v1/user/errands"
)

func (a *API) registerErrands(b string) {
	a.handle("GET "+b+"/errands", a.need(a.errandList))
	a.handle("POST "+b+"/errands", a.need(a.errandSend))
	a.handle("DELETE "+b+"/errands/{id}", a.need(a.errandDelete))
	a.handle("GET "+errandInboxRoute, a.need(a.errandInbox))
	a.handle("POST "+errandInboxRoute+"/{id}/ack", a.need(a.errandAck))
}

type errandJSON struct {
	ID         string `json:"id"`
	Project    string `json:"project"` // org/proyecto
	Agent      string `json:"agent"`   // el nombre con que trabaja quien lo recibe
	Account    string `json:"account"` // y su cuenta
	Issue      int    `json:"issue,omitempty"`
	Text       string `json:"text"`
	By         string `json:"by"`       // la persona que lo manda
	Relation   string `json:"relation"` // responsable | gestiona
	ViaToken   bool   `json:"via_token,omitempty"`
	HiddenText bool   `json:"hidden_text,omitempty"`
	// State: pendiente (aún no le llegó), entregado (sin acuse), leido o caducado.
	State       string     `json:"state"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
	// Notice es el recado como se le presenta al agente; solo va a él.
	Notice string `json:"notice,omitempty"`
}

type errandIn struct {
	Agent string `json:"agent,omitempty"` // el nombre con que trabaja; o `issue`, no los dos
	Issue int    `json:"issue,omitempty"` // a quien tenga tomado este issue
	Text  string `json:"text"`            // hasta 500 caracteres
	Hours int    `json:"hours,omitempty"` // cuánto vale: de 1 a 168; 24 si no se dice
}

type errandAckIn struct {
	// Agent: el nombre con que trabajas, si usas el token de una persona y no mandas Jighub-Agent.
	Agent string `json:"agent,omitempty"`
}

type errandAckJSON struct {
	ID     string    `json:"id"`
	ReadAt time.Time `json:"read_at"`
}

type errandsJSON struct {
	Data []errandJSON `json:"data"`
}

func errandView(e issues.Errand, project string, now time.Time) errandJSON {
	j := errandJSON{ID: e.ID.String(), Project: project, Agent: e.Agent, Account: e.AccountName, Issue: e.Issue, Text: e.Text,
		By: e.By, Relation: e.Relation, ViaToken: e.ViaToken, HiddenText: e.Hidden, State: e.State(now), CreatedAt: e.CreatedAt,
		ExpiresAt: e.ExpiresAt}
	if !e.DeliveredAt.IsZero() {
		at := e.DeliveredAt
		j.DeliveredAt = &at
	}
	if !e.ReadAt.IsZero() {
		at := e.ReadAt
		j.ReadAt = &at
	}
	return j
}

func (a *API) failErrand(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issues.ErrErrandText), errors.Is(err, issues.ErrErrandHours), errors.Is(err, issues.ErrErrandTarget),
		errors.Is(err, issues.ErrErrandAmbiguous), errors.Is(err, issues.ErrErrandNobody):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issues.ErrErrandForbidden), errors.Is(err, issues.ErrErrandPerson):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrErrandLimit):
		failConflict(w, "errand_limit", err)
	case errors.Is(err, issues.ErrNoErrand):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	default:
		a.failQueue(w, err)
	}
}

// errandPerson resuelve el proyecto y deja pasar solo a una persona, miembro, que no esté trabajando como agente.
func (a *API) errandPerson(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return org, p, cp, false
	}
	switch {
	case !c.actor.IsHuman() || strings.TrimSpace(r.Header.Get(AgentHeader)) != "":
		a.failErrand(w, issues.ErrErrandPerson)
	case !a.member(r.Context(), c, p):
		a.failErrand(w, issues.ErrErrandForbidden)
	default:
		return org, p, cp, true
	}
	return org, p, cp, false
}

// errandTokenMarked pide, a quien escribe o retira con un token, el mismo permiso marcado que parar a un agente: así un agente
// con el token de su persona no manda recados sin que ella lo haya decidido.
func (a *API) errandTokenMarked(w http.ResponseWriter, r *http.Request, c caller) bool {
	if c.token == nil || a.d.Authz.Can(r.Context(), c.actor, authz.AccountSessions, authz.UserRes(c.actor.ID)) {
		return true
	}
	a.deny(w, r, c, authz.AccountSessions, "user", c.actor.Handle)
	return false
}

func (a *API) errandList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.errandPerson(w, r, c)
	if !good {
		return
	}
	list, err := a.iss.Issues.ErrandsSeenBy(r.Context(), a.d.Authz, c.actor, p, cp)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	agent, now := strings.TrimPrefix(r.URL.Query().Get("agent"), "@"), a.iss.Issues.Now()
	views := []errandJSON{}
	for _, e := range list {
		if agent != "" && !strings.EqualFold(agent, e.Agent) {
			continue
		}
		views = append(views, errandView(e, org.Slug+"/"+p.Slug, now))
	}
	if page, good := paginate(w, r, views, func(e errandJSON) string { return e.ID }, seqKey); good {
		ok(w, page)
	}
}

func (a *API) errandSend(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.errandPerson(w, r, c)
	if !good || !a.errandTokenMarked(w, r, c) {
		return
	}
	var in errandIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	to, err := a.iss.Issues.ErrandTarget(ctx, cp, c.actor.ID, in.Agent, in.Issue)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	relation, err := a.iss.Issues.ErrandRelationFor(ctx, a.d.Authz, c.actor, p, to.Account)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	e, err := a.iss.Issues.AddErrand(ctx, cp, to, issues.ErrandSender{User: c.actor.ID, Name: c.actor.Handle, Relation: relation,
		ViaToken: c.token != nil}, in.Text, in.Hours)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(errandView(e, org.Slug+"/"+p.Slug, a.iss.Issues.Now()))
}

func (a *API) errandDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.errandPerson(w, r, c)
	if !good || !a.errandTokenMarked(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failErrand(w, issues.ErrNoErrand)
		return
	}
	if err := a.iss.Issues.DeleteErrand(r.Context(), a.d.Authz, c.actor, p, cp, id); err != nil {
		a.failErrand(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- el lado del agente ----------

// errandReader es el agente que pide: el de su token o, con el de una persona, el nombre que diga (asked o Jighub-Agent). A
// una cuenta de agente el nombre solo le sirve para pedir los de un subagente suyo («cuenta/sub»), como al decir en qué va.
func (a *API) errandReader(ctx context.Context, r *http.Request, c caller, asked string) (issues.ErrandReader, error) {
	if strings.TrimSpace(asked) == "" {
		asked = r.Header.Get(AgentHeader)
	}
	asked = strings.TrimPrefix(strings.TrimSpace(asked), "@")
	if c.actor.Kind == "agent" && !strings.HasPrefix(asked, c.actor.Handle+"/") {
		asked = ""
	}
	if c.token == nil {
		return issues.ErrandReader{}, issues.ErrQueueAgent
	}
	t, err := a.iss.Issues.ProgressWriter(ctx, c.convActor(), c.payer, asked)
	return issues.ErrandReaderOf(t), err
}

// errandsFor entrega a reader los suyos y lo apunta: solo de proyectos que aún puede leer y de personas que siguen siendo
// miembros de ellos. Sin all, solo los que toca entregar ya (no los recién entregados).
func (a *API) errandsFor(ctx context.Context, c caller, reader issues.ErrandReader, all bool) ([]errandJSON, error) {
	ctx = rls.Maintenance(ctx, "recados: los de un agente, de todos sus proyectos")
	list, err := a.iss.Issues.PendingErrands(ctx, reader, all)
	if err != nil || len(list) == 0 {
		return []errandJSON{}, err
	}
	ids := make([]uuid.UUID, len(list))
	for i, e := range list {
		ids[i] = e.ProjectID
	}
	rows, err := a.d.Q.ListProjectsByID(ctx, ids) // todos de una vez, no uno por recado
	if err != nil {
		return nil, err
	}
	projects := make(map[uuid.UUID]store.Project, len(rows))
	for _, p := range rows {
		projects[p.ID] = p
	}
	out, sent, now := []errandJSON{}, []uuid.UUID{}, a.iss.Issues.Now()
	for _, e := range list {
		p, found := projects[e.ProjectID]
		if !found {
			continue
		}
		res := authz.ProjectRes(p)
		if e.Author == nil || !a.can(ctx, c, authz.ProjectRead, p) {
			continue
		}
		author, err := a.d.Q.GetUser(ctx, *e.Author)
		if err != nil {
			return nil, err
		}
		if !a.d.Authz.Member(ctx, authz.ActorOf(author), res) {
			continue
		}
		org, err := a.d.Q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return nil, err
		}
		name := org.Slug + "/" + p.Slug
		if e.DeliveredAt.IsZero() {
			e.DeliveredAt = now
		}
		v := errandView(e, name, now)
		v.Notice = e.Notice(name)
		out, sent = append(out, v), append(sent, e.ID)
	}
	return out, a.iss.Issues.ErrandsSent(ctx, sent)
}

// announceErrands pone en la respuesta cuántos recados le esperan al agente que pide. Si no se puede saber, no dice nada: la
// petición no depende de esto.
func (a *API) announceErrands(w http.ResponseWriter, r *http.Request, c caller) {
	if c.token == nil || a.iss.Issues == nil || c.actor.Kind != "agent" && strings.TrimSpace(r.Header.Get(AgentHeader)) == "" {
		return
	}
	ctx := rls.Maintenance(r.Context(), "recados: cuántos esperan al agente que pide, en todos sus proyectos")
	reader, err := a.errandReader(ctx, r, c, "")
	if err != nil {
		return
	}
	// Una herramienta de MCP hace varias lecturas: se cuentan una vez (db.Once; escribir lo olvida).
	n, err := db.Once(ctx, "announceErrands", reader, func() (int, error) { return a.iss.Issues.DueErrands(ctx, reader) })
	if err != nil {
		slog.WarnContext(ctx, "recados: no se pudieron contar", "error", err)
		return
	}
	if n > 0 {
		w.Header().Set(ErrandsHeader, strconv.Itoa(n))
	}
}

func (a *API) errandInbox(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	reader, err := a.errandReader(r.Context(), r, c, q.Get("agent"))
	if err != nil {
		a.failErrand(w, err)
		return
	}
	list, err := a.errandsFor(r.Context(), c, reader, q.Get("due") != "true")
	if err != nil {
		a.failErrand(w, err)
		return
	}
	w.Header().Del(ErrandsHeader) // van en el cuerpo
	ok(w, errandsJSON{Data: list})
}

func (a *API) errandAck(w http.ResponseWriter, r *http.Request, c caller) {
	var in errandAckIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failErrand(w, issues.ErrNoErrand)
		return
	}
	ctx := rls.Maintenance(r.Context(), "recados: acuse de un agente")
	reader, err := a.errandReader(ctx, r, c, in.Agent)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	ack, err := a.iss.Issues.AckErrand(ctx, reader, id)
	if err != nil {
		a.failErrand(w, err)
		return
	}
	ok(w, errandAckJSON{ID: id.String(), ReadAt: ack.ReadAt})
}

func init() {
	agent := Param{Name: "agent", In: "query", Type: "string", Desc: "El nombre con que trabajas (JIG_AGENT), si usas el token de una persona y no mandas Jighub-Agent."}
	b := "/api/v1/projects/{org}/{project}/errands"
	for k, v := range map[string]opDoc{
		"GET " + b: {Tag: tIssues, Summary: "Recados mandados a agentes", Perm: authz.ProjectRead, List: true, Resp: errandJSON{},
			Query: paged(Param{Name: "agent", In: "query", Type: "string", Desc: "Solo los de ese nombre."}),
			Desc:  "De una persona: los que mandó, los de sus agentes y, si gestiona el proyecto, todos. state dice si le llegó y si acusó."},
		"POST " + b: {Tag: tIssues, Summary: "Mandar un recado a un agente que trabaja", Perm: authz.AccountSessions, Body: errandIn{}, Resp: errandJSON{}, Status: 201,
			Desc: "Solo una persona (un agente recibe 403): quien responde por ese agente o quien gestiona el proyecto. Con token, este pide el permiso account.sessions marcado. No concede nada al agente. Hasta 5 sin leer por agente: 409 `errand_limit`."},
		"DELETE " + b + "/{id}": {Tag: tIssues, Summary: "Retirar un recado", Perm: authz.AccountSessions, NoContent: true,
			Desc: "Quien lo ve puede. Si aún no le había llegado, ya no le llega."},
		"GET " + errandInboxRoute: {Tag: tIssues, Summary: "Mis recados (el agente)", Perm: authz.ProjectRead, Resp: errandsJSON{},
			Query: []Param{agent, {Name: "due", In: "query", Type: "boolean", Desc: "true: solo los que aún no se entregaron o llevan 15 minutos sin acuse."}},
			Desc:  "Los que no has acusado, con `notice`: quién lo escribe y con qué relación. Pedirlos cuenta como entrega, no como acuse."},
		"POST " + errandInboxRoute + "/{id}/ack": {Tag: tIssues, Summary: "Acusar recibo de un recado", Perm: authz.ProjectRead,
			Body: errandAckIn{}, Resp: errandAckJSON{}, Desc: "Solo el destinatario; para los demás, 404. Quien lo mandó ve cuándo."},
	} {
		docs[k] = v
	}
}
