package api

// Lo enviado a proyectos ajenos (community/enviado.go): en qué quedó y a quién le toca. Es de la persona de la credencial y de
// sus agentes, y solo de proyectos que la credencial puede leer y donde no se es miembro.

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

type sentItemJSON struct {
	Org       string    `json:"org"`
	Project   string    `json:"project"`
	Kind      string    `json:"kind"`             // proposal, issue, discussion, held, offer o claim
	Number    int       `json:"number,omitempty"` // falta si lo enviado no tiene número
	Title     string    `json:"title"`
	By        string    `json:"by"`
	Turn      string    `json:"turn"` // yours, theirs o done
	Summary   string    `json:"summary"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type sentJSON struct {
	Yours  int            `json:"yours"`
	Theirs int            `json:"theirs"`
	Done   int            `json:"done"`
	Items  []sentItemJSON `json:"items"`
}

const sentRoute = "GET /api/v1/user/contributions"

func (a *API) registerSent() {
	a.handle(sentRoute, a.need(a.sentList))
}

func init() {
	docs[sentRoute] = opDoc{Tag: tCommunity, Summary: "Lo que mandaste a proyectos ajenos y en qué quedó", Perm: authz.UserRead, Resp: sentJSON{},
		Query: []Param{{Name: "turn", In: "query", Type: "string", Desc: "`yours` (te toca hacer algo), `theirs` (esperas a quien mantiene) o `done` (terminado en los últimos 30 días). Sin él, todo. Las cifras son siempre del total."}},
		Desc:  "Propuestas, issues, discusiones, texto en espera, ofrecimientos de ayuda y tareas apartadas tuyas y de tus agentes en proyectos donde no eres miembro y que el token puede leer. `summary` dice qué pasa o qué hay que hacer. De lo que comentan otros sale quién y cuándo, no el texto."}
}

// sentProject es un proyecto ajeno con lo que hace falta para nombrarlo.
type sentProject struct{ org, slug string }

// sentProjects se queda con los proyectos ajenos que la credencial puede leer.
func (a *API) sentProjects(ctx context.Context, c caller, com *community.Service, u store.User) (map[uuid.UUID]sentProject, []uuid.UUID, error) {
	candidates, err := com.SentProjects(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	refs := map[uuid.UUID]sentProject{}
	var ids []uuid.UUID
	for _, id := range candidates {
		if len(ids) == community.SentMaxProjects {
			break
		}
		p, err := a.d.Q.GetProjectByID(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if p.JigdDoubtMs != nil || !a.can(ctx, c, authz.ProjectRead, p) || a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
			continue
		}
		org, err := a.d.Q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return nil, nil, err
		}
		refs[id] = sentProject{org.Slug, p.Slug}
		ids = append(ids, id)
	}
	return refs, ids, nil
}

func (a *API) sentList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.ID.String())
		return
	}
	turn := r.URL.Query().Get("turn")
	switch turn {
	case "", community.SentYours, community.SentTheirs, community.SentDone:
	default:
		fail(w, http.StatusBadRequest, "bad_request", "«turn» es yours, theirs o done.")
		return
	}
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return
	}
	refs, ids, err := a.sentProjects(ctx, c, com, *u)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	list, err := com.Sent(ctx, *u, ids)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := sentJSON{Items: []sentItemJSON{}}
	for _, it := range list {
		switch it.Turn {
		case community.SentYours:
			out.Yours++
		case community.SentTheirs:
			out.Theirs++
		default:
			out.Done++
		}
		if turn != "" && it.Turn != turn {
			continue
		}
		ref := refs[it.Project]
		out.Items = append(out.Items, sentItemJSON{Org: ref.org, Project: ref.slug, Kind: it.Kind, Number: it.Number, Title: it.Title,
			By: it.By, Turn: it.Turn, Summary: it.Summary, UpdatedAt: it.At, URL: a.webURL("/" + ref.org + "/" + ref.slug + it.Path)})
	}
	ok(w, out)
}
