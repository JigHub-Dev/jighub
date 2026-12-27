package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Issues entre proyectos en la API (docs/ISSUES.md, «Entre proyectos»). Todo es de la misma organización.
//
//	GET  .../issues/{n}           los lands de otro proyecto (`fixes otro#12`) traen `project`; si quien llama no puede leer ese
//	                              proyecto, el land sale con `hidden: true` y sin agente ni motivo. `closed_by_project` dice de
//	                              qué proyecto fue el land que lo cerró, y `moved_to` a dónde se transfirió (si se puede leer).
//	POST .../issues/{n}/transfer  {"project": "<slug>"}: lo lleva a otro proyecto de la organización. Pide project.land en los dos.

// readable pone en el contexto de la petición qué proyectos puede leer quien llama (conv.WithReadable): sin eso, una referencia o
// un land de otro proyecto sale oculto. Es la misma regla que projectFor: un proyecto que no se puede leer es como uno que no existe.
func (a *API) readable(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		var mu sync.Mutex
		var unread atomic.Bool
		known := map[uuid.UUID]bool{}
		// lookup lee un proyecto citado. Si la lectura falla se niega igual, y se apunta para decirlo.
		lookup := func(ctx context.Context, id uuid.UUID) (store.Project, bool) {
			p, err := a.d.Q.ProjectByID(ctx, id)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				slog.ErrorContext(ctx, "api: no se pudo leer un proyecto citado", "proyecto", id, "error", err)
				unread.Store(true)
			}
			return p, err == nil
		}
		f := func(ctx context.Context, id uuid.UUID) bool {
			mu.Lock() // nunca mientras se consulta: con db.Juntas la otra lectura se quedaría esperando
			good, found := known[id]
			mu.Unlock()
			if found {
				return good
			}
			p, read := lookup(ctx, id)
			if !read {
				return false // no se recuerda: otra mirada de la misma petición puede leerlo
			}
			good = a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p))
			mu.Lock()
			known[id] = good
			mu.Unlock()
			return good
		}
		member := func(ctx context.Context, id uuid.UUID) bool { // `cola:` en las búsquedas: la cola es de los miembros
			p, read := lookup(ctx, id)
			return read && a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p))
		}
		ctx := context.WithValue(r.Context(), unreadProjectsKey{}, &unread)
		h(w, r.WithContext(conv.WithMember(conv.WithReadable(ctx, f), member)), c)
	}
}

type unreadProjectsKey struct{}

// unreadProjects dice si en esta petición no se pudo leer algún proyecto citado: lo suyo sale oculto aunque quizá se pueda ver.
func unreadProjects(ctx context.Context) bool {
	unread, _ := ctx.Value(unreadProjectsKey{}).(*atomic.Bool)
	return unread != nil && unread.Load()
}

type transferIn struct {
	Project string `json:"project"` // slug del proyecto de destino, de la misma organización
}

type movedJSON struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
	URL     string `json:"url"`
}

type transferOut struct {
	issueJSON
	Org             string   `json:"org"`
	Project         string   `json:"project"`
	LostLabels      []string `json:"lost_labels,omitempty"`    // etiquetas del origen que el destino no tiene
	LostMilestone   string   `json:"lost_milestone,omitempty"` // hito del origen que el destino no tiene (por título)
	CarriedComments int      `json:"carried_comments"`
	TransferredFrom string   `json:"transferred_from"` // «proyecto#n» de origen
}

// issueTransfer: POST /issues/{number}/transfer. Pide project.land en el proyecto de origen y en el de destino; el destino debe
// ser de la misma organización, no estar archivado y poder leerse (si no, 404 como si no existiera). Responde 201 con el issue
// nuevo, que es el que vale desde ahora: el de origen queda cerrado como «no se hará» y su dirección lleva al nuevo.
func (a *API) issueTransfer(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	if _, err := a.iss.Issues.Load(ctx, cp, n); err != nil {
		a.failIssue(w, err)
		return
	}
	var in transferIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Project == "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `project`: el proyecto al que se transfiere.",
			campoerr.Dato{Field: "project", Expected: "el slug de otro proyecto de la organización"})
		return
	}
	dest, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slugInOrg(org.Slug, in.Project)})
	if sinLeer(w, r, err) {
		return
	}
	if err != nil || !a.can(ctx, c, authz.ProjectRead, dest) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto en la organización o no tienes acceso.")
		return
	}
	if !a.can(ctx, c, authz.ProjectLand, dest) {
		a.deny(w, r, c, authz.ProjectLand, "project", dest.ID.String())
		return
	}
	dcp := conv.Project{ID: dest.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: dest.Slug}
	res, err := a.iss.Issues.Transfer(ctx, cp, n, dcp, c.convActor())
	if err != nil {
		a.failIssue(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{
		OrgID: &org.ID, Action: audit.IssueTransferred, ResourceKind: "issue", IP: c.ip,
		ResourceID: org.Slug + "/" + p.Slug + "#" + strconv.Itoa(n),
		Detail:     map[string]any{"destino": org.Slug + "/" + dest.Slug + "#" + strconv.Itoa(res.Issue.Number), "origen": "api"},
	}.By(c.actor))
	// El traslado ya está hecho: si el nuevo no se puede leer entero, se responde con lo que devolvió el traslado.
	full, loadErr := a.iss.Issues.Load(ctx, dcp, res.Issue.Number)
	if loadErr != nil {
		slog.ErrorContext(ctx, "api: issue transferido sin poder leerlo", "proyecto", dest.ID, "número", res.Issue.Number, "error", loadErr)
		full = res.Issue
	}
	out := transferOut{
		issueJSON: issueView(a.base(org, dest), full), Org: org.Slug, Project: dest.Slug,
		LostLabels: res.LostLabels, LostMilestone: res.LostMilestone, CarriedComments: res.Comments,
		TransferredFrom: p.Slug + "#" + strconv.Itoa(n),
	}
	if loadErr != nil {
		out.Warnings = append(out.Warnings, said(w, "El traslado se hizo, pero el issue nuevo no se pudo leer entero: pídelo por su número."))
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

// slugInOrg admite «organización/proyecto», como se escribe en el resto, donde se pide un proyecto de la organización org.
func slugInOrg(org, project string) string {
	if o, slug, both := strings.Cut(project, "/"); both && strings.EqualFold(o, org) {
		return slug
	}
	return project
}
