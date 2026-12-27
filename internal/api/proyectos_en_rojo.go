package api

// GET /api/v1/user/red-projects: cuáles de los proyectos de quien llama (o, con `org`, los que puede ver de una organización)
// están en rojo, según la última corrida del verificador que jighub observó y el @verde (community.RedRuns). Sin archivados. Lo que no
// puede ver no se lee ni se cuenta.

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

type redProjectJSON struct {
	Project   string     `json:"project"`             // organización/proyecto
	RedSince  time.Time  `json:"red_since"`           // primera corrida roja que sigue al último verde
	LastRunAt time.Time  `json:"last_run_at"`         // cuándo terminó la última corrida
	Tip       int64      `json:"tip"`                 // @N que cubrió la última corrida
	GreenTip  int64      `json:"green_tip,omitempty"` // último @verde; 0 si nunca lo hubo
	GreenAt   *time.Time `json:"green_at,omitempty"`
	URL       string     `json:"url"`
}

func (a *API) redProjects(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	ctx := r.Context()
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: proyectos en rojo", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
	}
	want := strings.TrimSpace(r.URL.Query().Get("org"))
	var org store.Organization
	if want != "" {
		var err error
		if org, err = a.d.Q.GetOrgBySlug(ctx, want); err != nil {
			if sinLeer(w, r, err) {
				return
			}
			fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
			return
		}
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		broken(err)
		return
	}
	byID := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	for _, p := range visible {
		if want != "" && p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
			continue
		}
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	if want != "" && len(ids) == 0 && !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	red, err := com.RedRuns(ctx, ids)
	if err != nil {
		broken(err)
		return
	}
	orgs := map[uuid.UUID]string{}
	out := make([]redProjectJSON, 0, len(red))
	for _, x := range red {
		p := byID[x.Project]
		// Sin `org` son los suyos: lo público de otros no es su rojo. Se pregunta solo por los que están en rojo.
		if want == "" && !a.member(ctx, c, p) {
			continue
		}
		slug, found := orgs[p.OrgID]
		if !found {
			o, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				broken(err)
				return
			}
			slug = o.Slug
			orgs[p.OrgID] = slug
		}
		j := redProjectJSON{Project: slug + "/" + p.Slug, RedSince: x.Since, LastRunAt: x.At, Tip: x.Tip,
			URL: a.webURL("/" + slug + "/" + p.Slug + "/incidentes")}
		if x.HasOK {
			at := x.OKAt
			j.GreenTip, j.GreenAt = x.OKTip, &at
		}
		out = append(out, j)
	}
	if pg, good := paginate(w, r, out, func(j redProjectJSON) string { return j.Project }, seqKey); good {
		ok(w, pg)
	}
}
