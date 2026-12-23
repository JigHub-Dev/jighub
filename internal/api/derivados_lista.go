package api

// La red de derivados de un proyecto, como la página `/derivados`: cuáles puede ver quien pregunta y cuáles están al día.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type forkRowJSON struct {
	Project     string    `json:"project"` // organización/proyecto
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	Behind      *int      `json:"behind"` // cambios del original que le faltan; null: no se sabe
	URL         string    `json:"url"`
}

type forkListJSON struct {
	Origin   string        `json:"origin,omitempty"` // de dónde viene este proyecto, si es un derivado y puedes verlo
	Total    int           `json:"total"`
	UpToDate int           `json:"up_to_date"` // de los que se sabe, cuántos están al día
	Data     []forkRowJSON `json:"data"`
	// Truncated: se llegó al tope de la página (200) y puede haber más.
	Truncated bool `json:"truncated,omitempty"`
	// NextCursor va solo cuando truncated: con `cursor` se leen los siguientes.
	NextCursor *string `json:"next_cursor,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/forks"] = opDoc{Tag: tProys, Summary: "Derivados de un proyecto", Public: true, Perm: authz.ProjectRead, Resp: forkListJSON{}, Query: []Param{pCursor},
		Desc: "Los derivados que puedes leer, los más nuevos primero (200 por página), con cuántos cambios le faltan a cada uno (`behind`, de los 50 primeros de la página) y cuántos están al día. Si hay más, `truncated` y `next_cursor`: con `cursor` se siguen; `total` y `up_to_date` cuentan la página."}
}

func (a *API) forkList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.forksReady(w) {
		return
	}
	at, after, good := dateCursorOf(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	names, err := a.projectNames(ctx, c.actor)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	var viewer uuid.UUID
	if !c.actor.IsAnonymous() {
		viewer = c.actor.ID
	}
	rows, err := a.com.Com.ForksBefore(ctx, p.ID, viewer, at, after)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := forkListJSON{Data: []forkRowJSON{}, Truncated: len(rows) >= community.MaxForksListed}
	if o, _, err := a.com.Com.Origin(ctx, p); err == nil && o != nil {
		out.Origin = names[o.ID]
	}
	var tip uint64
	for _, f := range rows {
		name, seen := names[f.ID]
		if !seen || f.JigdDoubtMs != nil {
			continue
		}
		row := forkRowJSON{Project: name, Description: f.Description, CreatedAt: f.CreatedAt.Time, URL: a.webURL("/" + name)}
		if len(out.Data) == 0 {
			tip = a.forkTip(ctx, p)
		}
		if tip > 0 && len(out.Data) < proposals.NetworkMax {
			fork := store.Project{ID: f.ID, OrgID: f.OrgID, OriginTx: f.OriginTx, Visibility: f.Visibility}
			n, known, err := a.forks.Props.Behind(rls.WithOrgs(ctx, f.OrgID, p.OrgID), fork, p, tip)
			if err != nil {
				a.failCommunity(w, err)
				return
			}
			if known {
				row.Behind = &n
				if n == 0 {
					out.UpToDate++
				}
			}
		}
		out.Data = append(out.Data, row)
	}
	out.Total = len(out.Data)
	if out.Truncated {
		// El cursor sale de la última fila leída, aunque no se enseñe: si no, una página entera oculta no avanzaría.
		last := rows[len(rows)-1]
		next := dateCursor(last.CreatedAt.Time, last.ID)
		out.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, out)
}

// forkTip es la punta del original; sin ella la lista sale igual, sin la puesta al día.
func (a *API) forkTip(ctx context.Context, p store.Project) uint64 {
	tip, err := a.forks.Props.OriginTip(ctx, p)
	if err != nil {
		slog.WarnContext(ctx, "derivados: no se pudo leer la punta del original", "proyecto", p.ID, "error", err)
		return 0
	}
	return tip
}
