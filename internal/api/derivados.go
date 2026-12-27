package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/escritura"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/tope"
)

// Derivar un proyecto y «traer lo nuevo» del original. El trabajo y las reglas son los de la web: community.ForkNow y
// proposals.BringUpstream. Con jig ocupado aquí no hay cola (la de la web va atada a la sesión): se contesta 503 y se repite.

// ForkJig es lo que derivar pide a jig.
type ForkJig interface {
	community.Copier
	ProjectList(ctx context.Context) (jigd.ProjectList, error)
}

// ForkTools conecta derivar y traer; se pone con SetForks.
type ForkTools struct {
	Jig   ForkJig
	Cloud bool // en la nube el nombre en jig lleva la organización delante
	Hooks community.ForkHooks
	Props *proposals.Service
	// Hold aparta el sitio de lo que se trae y dice por qué si no cabe.
	Hold func(ctx context.Context, org, project uuid.UUID, by store.User, bytes int64) (func(entered bool), error)
}

const (
	forkRoute     = "POST /api/v1/projects/{org}/{project}/forks"
	upstreamRoute = "/api/v1/projects/{org}/{project}/upstream"
)

func init() {
	docs[forkRoute] = opDoc{Tag: tProys, Summary: "Derivar un proyecto", Perm: authz.ProjectCreate, Body: forkIn{}, Resp: projectJSON{}, Status: 201,
		Desc: "Copia el proyecto con su historia en `org`/`slug` (sin `slug`, el mismo nombre). Sin `org`, un original público va a tu espacio personal, si tienes y puedes crear en él; si no, a la organización del original. Nace privado. Además de `project.create` en el destino hay que leer el original, y escribir en él si no es público."}
	docs["GET "+upstreamRoute] = opDoc{Tag: tProys, Summary: "Lo nuevo del original de un derivado", Perm: authz.ProjectLand, Resp: upstreamJSON{},
		Query: []Param{{Name: "until", In: "query", Type: "integer", Desc: "Hasta qué @N del original; sin él, su punta."}},
		Desc:  "Lo que entraría al traer, sin escribir nada."}
	docs["POST "+upstreamRoute] = opDoc{Tag: tProys, Summary: "Traer lo nuevo del original", Perm: authz.ProjectLand, Body: pullIn{}, Resp: pulledJSON{},
		Desc: "Entra como un cambio del derivado. `from` y `to` son los del GET: si entretanto cambió, no entra nada."}
}

// SetForks registra las rutas de derivar y traer.
func (a *API) SetForks(t ForkTools) {
	a.forks = t
	a.handle(forkRoute, a.need(a.forkCreate))
	a.handle("GET /api/v1/projects/{org}/{project}/forks", a.any(a.forkList))
	a.handle("GET "+upstreamRoute, a.need(a.upstreamGet))
	a.handle("POST "+upstreamRoute, a.need(a.upstreamPull))
}

type forkIn struct {
	Org     string `json:"org,omitempty"` // sin él, ver defaultForkOrg
	Slug    string `json:"slug,omitempty"`
	Name    string `json:"name,omitempty"`
	Tx      uint64 `json:"tx,omitempty"` // el @N en que se corta; sin él, la punta
	NoNotes bool   `json:"no_notes,omitempty"`
}

func (a *API) forksReady(w http.ResponseWriter) bool {
	if a.forks.Jig == nil || a.forks.Props == nil || a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece esta operación por la API.")
		return false
	}
	return true
}

func (a *API) forkCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, origin, _, good := a.projectFor(w, r, c)
	if !good || !a.forksReady(w) {
		return
	}
	var in forkIn
	if !readStrict(w, r, &in) {
		return
	}
	ctx := r.Context()
	if act := community.DeriveAction(origin); !a.can(ctx, c, act, origin) {
		a.deny(w, r, c, act, "project", origin.ID.String())
		return
	}
	if origin.JigdUnlinkedName != nil {
		fail(w, http.StatusConflict, "conflict", "Este proyecto está desligado de jig: no se puede copiar.")
		return
	}
	slug := strings.TrimSpace(in.Org)
	if slug == "" {
		slug = a.defaultForkOrg(ctx, c, origin, r.PathValue("org"))
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, slug)
	// Lo del destino se mira en el destino: en la nube la petición va fijada a la organización del original y no vería sus miembros.
	dest := rls.WithOrg(ctx, org.ID)
	may := func(act authz.Action) bool { return a.d.Authz.Can(dest, c.actor, act, authz.OrgRes(org.ID)) }
	// De otra organización que no ve ni puede crear en ella no se le dice si existe; la del original ya la conoce.
	if err != nil || org.ID != origin.OrgID && !may(authz.OrgRead) && !may(authz.ProjectCreate) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso. "+a.forkTargetsHint(ctx, c))
		return
	}
	// La puerta de SSO de la ruta mira la organización del original; el destino va en el cuerpo.
	if shut, err := a.d.Authz.SSOShutsToken(dest, c.actor, org.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la política de la organización.")
		return
	} else if shut {
		fail(w, http.StatusForbidden, "sso_required", ssoNeeded(a.d.BaseURL, org.Slug))
		return
	}
	if !may(authz.ProjectCreate) {
		a.au.Log(ctx, audit.Event{Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"acción": string(authz.ProjectCreate), "origen": "api"}}.By(c.actor))
		msg, details := a.denialOf(c, authz.ProjectCreate)
		failDetails(w, http.StatusForbidden, "forbidden", msg+" "+a.forkTargetsHint(ctx, c), details)
		return
	}
	by, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	list, err := a.forks.Jig.ProjectList(ctx)
	if err != nil {
		a.failFork(w, err)
		return
	}
	di := community.DeriveInput{Origin: origin, Target: org, Slug: in.Slug, Name: in.Name, OriginTx: int64(min(in.Tx, 1<<62)), JigdProjects: list.Projects, By: by.ID}
	if strings.TrimSpace(di.Slug) == "" {
		di.Slug = origin.Slug
	}
	di.JigdName = onboarding.JigdName(a.forks.Cloud, org.Slug, strings.ToLower(strings.TrimSpace(di.Slug)))
	p, err := a.com.Com.ForkNow(dest, a.forks.Jig, by, c.actor, di, in.NoNotes, c.ip, a.forks.Hooks)
	if err != nil {
		a.failFork(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.projectView(dest, c, org, p, true))
}

// forkTargetsHint dice en cuáles de tus organizaciones puedes dejar un derivado, para quien nombró una donde no. Solo nombra
// organizaciones de quien pregunta: nada del original.
func (a *API) forkTargetsHint(ctx context.Context, c caller) string {
	rows, err := a.d.Q.ListOrgsForUser(rls.Maintenance(ctx, "derivar: las organizaciones de quien pide, para decirle dónde puede"), c.actor.ID)
	if err != nil {
		return ""
	}
	// Un agente obra en las organizaciones de quien responde por él, sin ser miembro: también cuentan. Lo que puede lo dice Can.
	if t := c.actor.Token; t != nil && t.Responsible != nil {
		theirs, err := a.d.Q.ListOrgsForUser(rls.Maintenance(ctx, "derivar: las organizaciones de quien responde por el agente"), *t.Responsible)
		if err != nil {
			return ""
		}
		for _, o := range theirs {
			if !slices.ContainsFunc(rows, func(r store.ListOrgsForUserRow) bool { return r.ID == o.ID }) {
				rows = append(rows, o)
			}
		}
	}
	if len(rows) == 0 {
		// No es cosa del token: no hay dónde dejarlo. Se dice cómo proponer sin derivar.
		return "No eres miembro de ninguna organización, así que no tienes dónde dejar un derivado: pide que te inviten a una o propón sin derivar (en jh, «jh propuesta abrir» o «jh escribir»; en MCP, propose_change con files)."
	}
	var can []string
	for _, o := range rows {
		there := rls.WithOrg(ctx, o.ID)
		if !a.d.Authz.Can(there, c.actor, authz.ProjectCreate, authz.OrgRes(o.ID)) {
			continue
		}
		if shut, err := a.d.Authz.SSOShutsToken(there, c.actor, o.ID); err != nil || shut {
			continue
		}
		can = append(can, o.Slug)
	}
	if len(can) == 0 {
		// A una persona casi siempre le falta la casilla, que no es «Crear proyectos»: se la nombra.
		if t := c.actor.Token; t != nil && c.actor.Kind == "person" && (!t.Carries(authz.ProjectCreate) || len(t.ProjectIDs) > 0) {
			return "Derivar pide «" + authz.ActionLabel(authz.ProjectCreate) + "» (project.create), sin límite de proyectos: repite «" + terminalid.Nombre +
				" entrar " + strings.TrimRight(a.d.BaseURL, "/") + "» (o crea otro token), elige «Todos los que puedes ver» y márcalo."
		}
		return "Con este token no puedes crear proyectos en ninguna de tus organizaciones: hace falta el permiso de crear proyectos, sin límite de proyectos; pídeselo a quien responda por ti o a quien administre una de ellas."
	}
	slices.Sort(can)
	return "Puedes dejar el derivado en: " + strings.Join(can, ", ") + " (`org`)."
}

// defaultForkOrg es el destino cuando no se nombra: el espacio personal de quien deriva, si el original es público (lo demás no
// sale de su organización) y puede crear ahí; si no, own, la del original. Un agente no tiene espacio propio y se queda en own:
// el de quien responde por él hay que nombrarlo.
func (a *API) defaultForkOrg(ctx context.Context, c caller, origin store.Project, own string) string {
	if origin.Visibility != authz.VisPublic {
		return own
	}
	id, err := a.d.Q.PersonalSpaceOf(rls.Maintenance(ctx, "destino por omisión al derivar"), c.actor.ID)
	if err != nil {
		return own
	}
	mine := rls.WithOrg(ctx, id)
	if !a.d.Authz.Can(mine, c.actor, authz.ProjectCreate, authz.OrgRes(id)) {
		return own
	}
	if shut, err := a.d.Authz.SSOShutsToken(mine, c.actor, id); err != nil || shut {
		return own
	}
	org, err := a.d.Q.GetOrg(mine, id)
	if err != nil {
		return own
	}
	return org.Slug
}

func (a *API) failFork(w http.ResponseWriter, err error) {
	after, _, busy := jigd.CopyRetry(err)
	var ae *accounts.Error
	var je *jigd.Error
	switch {
	case errors.Is(err, community.ErrCopyTurn), busy:
		tope.SetRetryAfter(w.Header(), max(after, 10*time.Second))
		fail(w, http.StatusServiceUnavailable, "server_busy", "Ahora no hay turno para copiar. Vuelve a pedirlo en un momento.")
	case community.IsUser(err) && accounts.KindOf(err) == 0:
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.As(err, &ae):
		a.failAccounts(w, err)
	case jigd.MaybeDone(err):
		fail(w, http.StatusBadGateway, "unknown_outcome", jigd.Plain(err))
	case errors.Is(err, authz.ErrDiskFull):
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.Is(err, espacio.ErrUnmeasured), errors.Is(err, jigd.ErrUnavailable):
		fail(w, http.StatusServiceUnavailable, "unavailable", "jigd no responde ahora; reintenta en unos segundos.")
	case errors.As(err, &je):
		fail(w, http.StatusBadGateway, "upstream_error", "No se pudo copiar el proyecto. "+jigd.Plain(err))
	default:
		a.failCommunity(w, err)
	}
}

type upstreamChange struct {
	Tx     uint64 `json:"tx"`
	Agent  string `json:"agent"`
	Motive string `json:"motive"`
	signedJSON
}

type upstreamFile struct {
	Path    string `json:"path"`
	Op      string `json:"op"` // add | modify | delete
	OldPath string `json:"old_path,omitempty"`
}

type upstreamJSON struct {
	Origin string `json:"origin"` // organización/proyecto
	From   uint64 `json:"from"`
	To     uint64 `json:"to"`
	Tip    uint64 `json:"tip"`
	Behind uint64 `json:"behind"` // cuántos cambios del original le faltan: tip - from
	// Waiting es la aprobación que retiene lo último que se trajo: hasta que se decida no se trae más.
	Waiting        string           `json:"waiting,omitempty"`
	ReviewRequired bool             `json:"review_required,omitempty"` // el proyecto exige revisión: no se puede traer
	Changes        []upstreamChange `json:"changes"`
	Omitted        int              `json:"omitted,omitempty"`
	Files          []upstreamFile   `json:"files"`
	Clashes        []string         `json:"clashes"`
	Resolve        string           `json:"resolve,omitempty"` // con choques, cómo resolverlos con jig
	Excluded       []string         `json:"excluded"`          // jig.toml de otra organización, que por aquí no entran
	Left           []string         `json:"left"`              // los que se dejaron fuera antes y siguen distintos
}

type pullIn struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
	// AllowSecrets confirma las rutas de un 422 `possible_secret`: traer claves a un proyecto que lee gente que no ve el original.
	AllowSecrets []string `json:"allow_secrets,omitempty"`
}

type pulledJSON struct {
	Tx       uint64   `json:"tx,omitempty"`
	Approval string   `json:"approval,omitempty"` // una zona protegida lo retuvo
	Nothing  bool     `json:"nothing,omitempty"`  // ya tenía ese contenido
	Excluded []string `json:"excluded"`
}

// pullMay decide con la cuenta y el token de c, en la organización de cada proyecto.
func (a *API) pullMay(c caller) proposals.MayProject {
	return func(ctx context.Context, act authz.Action, p store.Project) bool {
		return a.can(rls.WithOrg(ctx, p.OrgID), c, act, p)
	}
}

// pullable es lo común de ver y traer: un derivado que se puede escribir y un original a la vista.
func (a *API) pullable(w http.ResponseWriter, r *http.Request, c caller) (p, origin store.Project, name string, good bool) {
	_, p, _, good = a.projectFor(w, r, c)
	if !good || !a.forksReady(w) || !a.needLand(w, r, c, p, "project", p.ID.String()) || !a.gateBlocked(w, r, c, p) {
		return p, origin, "", false
	}
	if p.ArchivedAt.Valid {
		fail(w, http.StatusForbidden, codeArchived, msgArchived)
		return p, origin, "", false
	}
	o, org := a.forks.Props.PullOrigin(r.Context(), p, a.pullMay(c))
	if o == nil {
		fail(w, http.StatusNotFound, "not_found", proposals.ErrNoOrigin.Msg)
		return p, origin, "", false
	}
	return p, *o, org.Slug + "/" + o.Slug, true
}

func (a *API) upstreamGet(w http.ResponseWriter, r *http.Request, c caller) {
	p, origin, name, good := a.pullable(w, r, c)
	if !good {
		return
	}
	var until uint64
	if v := strings.TrimPrefix(r.URL.Query().Get("until"), "@"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "invalid_request", "until es un @N.")
			return
		}
		until = n
	}
	ctx := r.Context()
	pull, err := a.forks.Props.PreviewPull(ctx, p, origin, until)
	if err != nil {
		a.failProp(w, err)
		return
	}
	review, err := accounts.ReviewRequired(ctx, a.d.Q, p.JigdProject)
	out := upstreamJSON{Origin: name, From: pull.From, To: pull.To, Tip: pull.Tip, Waiting: pull.Waiting, ReviewRequired: review || err != nil,
		Changes: []upstreamChange{}, Omitted: pull.Omitted, Files: []upstreamFile{}, Clashes: append([]string{}, pull.Clashes...),
		Excluded: append([]string{}, pull.Excluded...), Left: append([]string{}, pull.Left...)}
	if pull.Tip > pull.From {
		out.Behind = pull.Tip - pull.From
	}
	if len(pull.Clashes) > 0 {
		out.Resolve = proposals.PullResolve(pull.To)
	}
	for _, rec := range pull.Changes {
		out.Changes = append(out.Changes, upstreamChange{Tx: rec.Tx, Agent: rec.Agent, Motive: mensaje.Titulo(rec.Motive)})
	}
	// Son cambios del original, que quien pide puede leer (pullable): se firman con sus propuestas.
	signRows(rls.WithOrg(ctx, origin.OrgID), a, origin.ID, out.Changes, func(c *upstreamChange) shown { return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON} })
	for _, f := range pull.Files {
		out.Files = append(out.Files, upstreamFile{Path: f.Path, Op: f.Op, OldPath: f.OldPath})
	}
	ok(w, out)
}

func (a *API) upstreamPull(w http.ResponseWriter, r *http.Request, c caller) {
	p, origin, name, good := a.pullable(w, r, c)
	if !good {
		return
	}
	var in pullIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.From == 0 || in.To <= in.From {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Manda `from` y `to` como los da el GET de esta ruta.")
		return
	}
	ctx := r.Context()
	if need, err := accounts.ReviewRequired(ctx, a.d.Q, p.JigdProject); err != nil || need {
		fail(w, http.StatusForbidden, "review_required", jigd.ReviewMessage)
		return
	}
	by, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	agent, human := escritura.Identity(ctx, a.d.Q, by)
	out, err := a.forks.Props.BringUpstream(ctx, p, origin, name, proposals.PullOrder{
		By: by, Actor: c.actor, Agent: agent, Human: human, From: in.From, To: in.To, IP: c.ip, AllowSecrets: in.AllowSecrets,
		Allowed: func(ctx context.Context) error {
			now, err := a.reauth(r, c)
			if err != nil {
				return proposals.Refuse("El token dejó de ser válido. No entró nada.")
			}
			return a.forks.Props.PullStill(ctx, p.ID, origin.ID, by.ID, a.pullMay(now))
		},
		Hold: func(ctx context.Context, bytes int64) (func(bool), error) {
			return a.forks.Hold(ctx, p.OrgID, p.ID, by, bytes)
		},
	})
	if err != nil {
		if a.failReveal(w, err) {
			return
		}
		a.failProp(w, err)
		return
	}
	ok(w, pulledJSON{Tx: out.Tx, Approval: out.Approval, Nothing: out.Nothing, Excluded: append([]string{}, out.Excluded...)})
}
