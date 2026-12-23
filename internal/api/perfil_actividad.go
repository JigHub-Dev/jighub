package api

// El año de actividad de una cuenta por semanas y en qué proyectos trabajó, con lo que le verificaron. Mismas reglas que el
// perfil: quien no lo ve recibe el 404 de uno inventado, y solo se cuenta en los proyectos que quien llama puede leer. Se lee
// cada vez.
//
//	GET /api/v1/users/{user}/contributions

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// contributionProjectsMax son los proyectos que se listan, lo último tocado primero.
const contributionProjectsMax = 50

type contributionCountsJSON struct {
	Lands     int `json:"lands"` // cambios que siguen en el tronco
	Issues    int `json:"issues"`
	Proposals int `json:"proposals"`
	Reviews   int `json:"reviews"`
	Reverted  int `json:"reverted"` // no suman
	Total     int `json:"total"`
}

type contributionWeekJSON struct {
	Week string `json:"week"` // el lunes, AAAA-MM-DD (UTC)
	contributionCountsJSON
}

type contributionProjectJSON struct {
	Project  string    `json:"project"` // organización/proyecto
	Lands    int       `json:"lands"`
	Kept     int       `json:"kept"`
	Reverted int       `json:"reverted"`
	Green    int       `json:"green"`    // de los que siguen, los cubiertos por una corrida en verde
	Reviewed int       `json:"reviewed"` // de los que siguen, los que aprobó una persona
	LastAt   time.Time `json:"last_at"`
	URL      string    `json:"url"`
}

type contributionModelJSON struct {
	Model  string    `json:"model"`
	Lands  int       `json:"lands"`
	LastAt time.Time `json:"last_at"`
}

type contributionsJSON struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind"`
	// Solo de un agente: el modelo que declara su responsable, quién responde y los modelos que jig anotó en sus cambios.
	DeclaredModel string                    `json:"declared_model,omitempty"`
	Responsible   *respJSON                 `json:"responsible,omitempty"`
	Models        []contributionModelJSON   `json:"models"`
	Totals        contributionCountsJSON    `json:"totals"`
	Weeks         []contributionWeekJSON    `json:"weeks"`
	Projects      []contributionProjectJSON `json:"projects"`
	URL           string                    `json:"url"`
}

func countsJSON(a community.Activity) contributionCountsJSON {
	return contributionCountsJSON{Lands: a.Lands, Issues: a.Issues, Proposals: a.Proposals, Reviews: a.Reviews, Reverted: a.Reverted, Total: a.Total()}
}

func (a *API) userContributions(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	actor := c.actor
	if a.viewer(ctx, c) == nil { // sin `user.read` el perfil se mira como sin cuenta
		actor = authz.Anonymous()
	}
	who, _, good := a.profileTarget(w, r, com, actor, community.TieNone)
	if !good {
		return
	}
	// Los cambios de una persona suman los de sus agentes; los de un agente, solo los suyos (como en el perfil).
	fam := []store.User{who}
	var err error
	if who.Kind != "agent" {
		if fam, err = com.Family(ctx, who.ID); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	names, err := a.projectNames(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	ids := make([]uuid.UUID, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	users := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		users[i] = u.ID
	}
	handles := com.JigNames(ctx, fam)
	now := time.Now().UTC()
	days, err := com.Contributions(ctx, handles, users, ids, now.AddDate(-1, 0, -7))
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := contributionsJSON{Handle: who.Handle, Kind: who.Kind, Models: []contributionModelJSON{}, Weeks: []contributionWeekJSON{},
		Projects: []contributionProjectJSON{}, URL: a.webURL("/u/" + who.Handle)}
	var total community.Activity
	for _, wk := range community.ActivityWeeks(days, now) {
		out.Weeks = append(out.Weeks, contributionWeekJSON{Week: wk.Monday.Format(time.DateOnly), contributionCountsJSON: countsJSON(wk.Activity)})
		total.Lands += wk.Lands
		total.Issues += wk.Issues
		total.Proposals += wk.Proposals
		total.Reviews += wk.Reviews
		total.Reverted += wk.Reverted
	}
	out.Totals = countsJSON(total)
	work, err := com.WorkByProject(ctx, handles, ids, contributionProjectsMax)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	for _, p := range work {
		name := names[p.ProjectID]
		org, project, _ := strings.Cut(name, "/")
		out.Projects = append(out.Projects, contributionProjectJSON{Project: name, Lands: p.Lands, Kept: p.Kept, Reverted: p.Reverted,
			Green: p.Green, Reviewed: p.Reviewed, LastAt: p.Last, URL: a.webURL("/" + org + "/" + project)})
	}
	if who.Kind == "agent" {
		out.DeclaredModel = who.DeclaredModel
		out.Responsible = a.userView(ctx, who).Responsible
		models, err := com.Models(ctx, who.Handle, ids)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		for _, m := range models {
			out.Models = append(out.Models, contributionModelJSON{Model: m.Model, Lands: m.Lands, LastAt: m.Last})
		}
	}
	ok(w, out)
}

func init() {
	docs["GET /api/v1/users/{user}/contributions"] = opDoc{Tag: tCommunity, Summary: "Actividad del último año de una cuenta", Public: true, Resp: contributionsJSON{},
		Desc: "Por semanas (de lunes a domingo, UTC): cambios que siguen en el tronco, issues cerrados como resueltos, propuestas unidas y revisiones; " +
			"los revertidos se ven y no suman. En `projects`, dónde trabajó y qué quedó en verde o aprobó una persona. De un agente, además, su modelo y quién " +
			"responde por él. Solo cuenta los proyectos que puedes leer."}
}
