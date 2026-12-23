package api

// Los equipos de la organización, para saber a quién mencionar o pedir revisión. Aquí se leen; se cambian en equipos_gestion.go.
// No dice a qué proyectos accede cada equipo.

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

type teamJSON struct {
	Slug        string `json:"slug"` // se menciona y se pide revisión como organización/slug
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parent      string `json:"parent,omitempty"` // el slug del equipo del que cuelga
	Members     int    `json:"members"`          // solo los directos
	URL         string `json:"url,omitempty"`    // la página web; va al crearlo
}

type teamMemberJSON struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
	Kind        string `json:"kind"`
	Maintainer  bool   `json:"maintainer"`
}

type teamDetailJSON struct {
	teamJSON
	Subteams []string          `json:"subteams"` // los que cuelgan directamente
	People   []teamMemberJSON  `json:"people"`   // los miembros directos
	Projects []teamProjectJSON `json:"projects"` // a los que llega, entre los que quien pregunta puede leer
	// ReviewAssignment es cómo se reparte lo que se le pide revisar.
	ReviewAssignment teamReviewJSON `json:"review_assignment"`
}

// teamReviewJSON es el reparto de revisiones de un equipo.
type teamReviewJSON struct {
	Method string `json:"method"`          // off (apagado), turno o carga
	Count  int    `json:"count,omitempty"` // a cuántas personas; sin él, a una
}

type teamProjectJSON struct {
	Project string `json:"project"`
	Role    string `json:"role"`
	From    string `json:"from,omitempty"` // el equipo del que se hereda; sin él, se le dio a este
}

const (
	teamsRoute = "GET /api/v1/orgs/{org}/teams"
	teamRoute  = "GET /api/v1/orgs/{org}/teams/{team}"
)

func init() {
	docs[teamsRoute] = opDoc{Tag: tOrgs, Summary: "Equipos de una organización", Perm: authz.OrgRead, List: true, Resp: teamJSON{},
		Query: paged(Param{Name: "member", In: "query", Type: "string", Desc: "Solo los equipos en los que está esa cuenta; `@me`, la de quien pregunta. Cuenta la pertenencia directa."})}
	docs[teamRoute] = opDoc{Tag: tOrgs, Summary: "Un equipo y sus miembros", Perm: authz.OrgRead, Resp: teamDetailJSON{},
		Desc: "Los miembros y subequipos directos, y los proyectos a los que llega el equipo (propios y heredados) entre los que puedes leer. " +
			"Para pedir una revisión a todo el equipo se usa `organización/equipo`. Con `review_assignment.method` distinto de " +
			"`off`, esa petición se reparte: llega solo a `count` de sus personas, por turno (`turno`) o a quien menos tiene pendiente (`carga`)."}
}

func (a *API) registerTeams() {
	a.handle(teamsRoute, a.need(a.teamList))
	a.handle(teamRoute, a.need(a.teamGet))
}

// teamsOf son los equipos de la organización por su slug, con el de cada padre; con false ya respondió.
func (a *API) teamsOf(w http.ResponseWriter, r *http.Request, c caller) ([]teamJSON, []store.ListTeamsRow, bool) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return nil, nil, false
	}
	rows, err := a.d.Q.ListTeams(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los equipos.")
		return nil, nil, false
	}
	slugs := make(map[uuid.UUID]string, len(rows))
	for _, t := range rows {
		slugs[t.ID] = t.Slug
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Slug < rows[j].Slug })
	out := make([]teamJSON, len(rows))
	for i, t := range rows {
		out[i] = teamJSON{Slug: t.Slug, Name: t.Name, Description: t.Description, Members: int(t.Members)}
		if t.ParentTeamID != nil {
			out[i].Parent = slugs[*t.ParentTeamID]
		}
	}
	return out, rows, true
}

func (a *API) teamList(w http.ResponseWriter, r *http.Request, c caller) {
	out, rows, good := a.teamsOf(w, r, c)
	if !good {
		return
	}
	if member := r.URL.Query().Get("member"); member != "" {
		kept, err := a.teamsWith(r.Context(), c, out, rows, member)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los equipos.")
			return
		}
		out = kept
	}
	if pg, good := paginate(w, r, out, func(t teamJSON) string { return t.Slug }, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) teamGet(w http.ResponseWriter, r *http.Request, c caller) {
	teams, rows, good := a.teamsOf(w, r, c)
	if !good {
		return
	}
	slug := r.PathValue("team")
	for i, t := range teams {
		if t.Slug != slug {
			continue
		}
		members, err := a.d.Q.ListTeamMembers(r.Context(), rows[i].ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el equipo.")
			return
		}
		reach, err := a.teamProjects(r.Context(), c, rows[i].ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el equipo.")
			return
		}
		out := teamDetailJSON{teamJSON: t, Subteams: []string{}, People: []teamMemberJSON{}, Projects: reach, ReviewAssignment: teamReviewJSON{Method: "off"}}
		if a.d.Accounts != nil {
			rule, err := a.d.Accounts.TeamReviewRule(r.Context(), rows[i].ID)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el equipo.")
				return
			}
			if rule.On() {
				out.ReviewAssignment = teamReviewJSON{Method: rule.Method, Count: rule.Count}
			}
		}
		for _, child := range teams {
			if child.Parent == slug {
				out.Subteams = append(out.Subteams, child.Slug)
			}
		}
		for _, m := range members {
			out.People = append(out.People, teamMemberJSON{Handle: m.Handle, DisplayName: m.DisplayName, Kind: m.Kind, Maintainer: m.Maintainer})
		}
		ok(w, out)
		return
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese equipo.")
}

// teamProjects son los proyectos a los que llega un equipo, como en su ficha de la web: solo los que quien pregunta puede leer.
func (a *API) teamProjects(ctx context.Context, c caller, team uuid.UUID) ([]teamProjectJSON, error) {
	access, err := a.d.Q.ListTeamAccess(ctx, team)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(access))
	for _, x := range access {
		ids = append(ids, x.ProjectID)
	}
	readable, err := a.d.Authz.ReadableAmong(ctx, c.actor, ids)
	if err != nil {
		return nil, err
	}
	visible := map[uuid.UUID]bool{}
	for _, p := range readable {
		visible[p.ID] = true
	}
	out := []teamProjectJSON{}
	for _, x := range access {
		if !visible[x.ProjectID] {
			continue
		}
		row := teamProjectJSON{Project: x.ProjectSlug, Role: x.Role}
		if !x.Direct {
			row.From = x.FromSlug
		}
		out = append(out, row)
	}
	return out, nil
}

// teamsWith deja los equipos en los que está member (un nombre de usuario o `@me`). Una cuenta que no existe no está en ninguno:
// no dice si existe.
func (a *API) teamsWith(ctx context.Context, c caller, teams []teamJSON, rows []store.ListTeamsRow, member string) ([]teamJSON, error) {
	id := c.actor.ID
	if member != "@me" {
		u, err := a.d.Q.GetUserByHandle(ctx, strings.ToLower(member))
		if errors.Is(err, pgx.ErrNoRows) {
			return []teamJSON{}, nil
		}
		if err != nil {
			return nil, err
		}
		id = u.ID
	}
	if len(rows) == 0 {
		return teams, nil
	}
	mine, err := a.d.Q.ListTeamIDsOfMember(ctx, store.ListTeamIDsOfMemberParams{OrgID: rows[0].OrgID, UserID: id})
	if err != nil {
		return nil, err
	}
	in := map[uuid.UUID]bool{}
	for _, t := range mine {
		in[t] = true
	}
	out := []teamJSON{}
	for i, t := range teams {
		if in[rows[i].ID] {
			out = append(out, t)
		}
	}
	return out, nil
}
