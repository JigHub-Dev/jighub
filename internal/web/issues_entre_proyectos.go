package web

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strconv"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Issues entre proyectos de la misma organización: referencias `otro#12` (con visibilidad), cierre cruzado `fixes otro#12` y
// transferencia. Servicio: internal/issues (link.go, transfer.go). Guía: docs/ISSUES.md.

func init() {
	avisoDeIssues("issue-transferido", "ok", textos.IssuesNAvisoIssueTransferido)
	avisoDeIssues("issue-transfer-mismo", "aviso", textos.IssuesNAvisoIssueTransferMismo)
	avisoDeIssues("issue-transfer-proyecto", "aviso", textos.IssuesNAvisoIssueTransferProyecto)
	avisoDeIssues("issue-transfer-hecho", "aviso", textos.IssuesNAvisoIssueTransferHecho)
	avisoDeIssues("issue-transfer-cambio", "aviso", textos.IssuesNAvisoIssueTransferCambio)
	avisoDeIssues("issue-transfer-permiso", "aviso", textos.IssuesNAvisoIssueTransferPermiso)
	avisoDeIssues("issue-transfer-sin-valor", "aviso", textos.IssuesNAvisoIssueTransferSinValor)
}

// withReadable pone en el contexto de la petición qué proyectos puede leer quien mira (conv.WithReadable): sin eso, una referencia
// a otro proyecto no se enlaza. Es la misma regla que s.canView: un proyecto que no se puede leer es como uno que no existe.
// Los que no se pudieron ni consultar se niegan igual y quedan apuntados (unreadCited) para decirlo en la página.
func (s *Server) withReadable(r *http.Request, u *store.User) *http.Request {
	actor := actorOf(u)
	if a, ok := ctxActor(r.Context()); ok { // petición con token: vale su alcance
		actor = a
	}
	var mu sync.Mutex
	known := map[uuid.UUID]bool{}
	failed := map[uuid.UUID]bool{}
	f := func(ctx context.Context, id uuid.UUID) bool {
		mu.Lock() // nunca mientras se consulta: con db.Juntas la otra lectura se quedaría esperando
		v, ok := known[id]
		mu.Unlock()
		if ok {
			return v
		}
		p, err := s.q.ProjectByID(ctx, id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			slog.ErrorContext(ctx, "no se pudo leer un proyecto citado", "proyecto", id, "error", err)
			mu.Lock()
			failed[id] = true
			mu.Unlock()
			return false // se niega sin recordarlo: otra mirada de la misma petición puede leerlo
		}
		if err == nil {
			v = s.authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p))
		}
		mu.Lock()
		known[id] = v
		mu.Unlock()
		return v
	}
	ctx := context.WithValue(conv.WithReadable(r.Context(), f), unreadCitedKey{}, func() map[uuid.UUID]bool {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(failed)
	})
	return s.withMember(r.WithContext(ctx), u)
}

type unreadCitedKey struct{}

// unreadCited son los proyectos citados que no se pudieron consultar en lo que va de petición.
func unreadCited(ctx context.Context) map[uuid.UUID]bool {
	if f, ok := ctx.Value(unreadCitedKey{}).(func() map[uuid.UUID]bool); ok {
		return f()
	}
	return nil
}

// withMember pone en el contexto de qué proyectos es miembro quien mira (conv.WithMember): sin eso, `cola:` no encuentra nada.
func (s *Server) withMember(r *http.Request, u *store.User) *http.Request {
	actor := actorOf(u)
	if a, ok := ctxActor(r.Context()); ok { // petición con token: vale su alcance
		actor = a
	}
	return r.WithContext(conv.WithMember(r.Context(), func(ctx context.Context, id uuid.UUID) bool {
		p, err := s.q.ProjectByID(ctx, id)
		return err == nil && s.authz.Member(ctx, actor, authz.ProjectRes(p))
	}))
}

// transferTargets son los proyectos de la organización donde quien mira puede entrar cambios (triaje): los candidatos a
// destino, sin el actual ni los archivados. unread: no se pudieron leer, que no es lo mismo que no haber a dónde.
func (s *Server) transferTargets(ctx context.Context, ref vbase.ProjectRef, u *store.User) (out []vbase.TransferTarget, unread bool) {
	all, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		slog.WarnContext(ctx, "issue: proyectos a los que transferir", "error", err)
		return nil, true
	}
	var candidates []store.Project
	for _, p := range all {
		if p.OrgID == ref.Org.ID && p.ID != ref.Project.ID && !p.ArchivedAt.Valid && !p.IssuesOff {
			candidates = append(candidates, p)
		}
	}
	actor, ok := ctxActor(ctx)
	if !ok {
		actor = actorOf(u)
	}
	// Con varios, sus roles se leen de una vez (authz.Tanda); si eso falla, se pregunta por cada uno. A quien es dueño de la
	// organización no se le mira proyecto por proyecto: la tanda serían dos consultas de más.
	az := s.authz
	if len(candidates) > 1 {
		if role, err := s.authz.OrgRole(ctx, actor, ref.Org.ID); err != nil || role != authz.RoleOwner {
			if batch, err := s.authz.Tanda(ctx, actor.ID, candidates); err == nil {
				az = batch
			}
		}
	}
	for _, p := range candidates {
		if az.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
			out = append(out, vbase.TransferTarget{Slug: p.Slug, Name: p.Name, Visibility: p.Visibility, JigdProject: p.JigdProject})
		}
	}
	return out, false
}

// issueTransfer lleva el issue a otro proyecto de la misma organización (POST issues/{n}/transferir). Hace falta project.land en
// los dos: en el de origen lo comprueba s.writer; el destino, aquí.
func (s *Server) issueTransfer(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	slug := r.FormValue("proyecto")
	if slug == "" {
		s.issueBack(w, r, ref, i, nil, "issue-transfer-sin-valor", "gestion")
		return
	}
	dest, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: slug})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.issueBack(w, r, ref, i, err, "", "gestion") // no se pudo leer: «no se guardó», no «no existe»
		return
	}
	if err != nil || !s.canView(ctx, dest, &u) {
		s.issueBack(w, r, ref, i, issues.ErrTransferProject, "", "gestion") // un proyecto que no se puede leer es como uno que no existe
		return
	}
	destRef := vbase.ProjectRef{Org: ref.Org, Project: dest}
	if !s.can(ctx, &u, authz.ProjectLand, destRef) {
		s.issueBack(w, r, ref, i, nil, "issue-transfer-permiso", "gestion")
		return
	}
	res, err := s.issues.Transfer(ctx, convProject(ref), i.Number, convProject(destRef), convActor(u))
	if err != nil {
		s.issueBack(w, r, ref, i, err, "", "gestion")
		return
	}
	s.auditIssueTransfer(ctx, r, ref, destRef, i.Number, res.Issue.Number, authz.ActorOf(u))
	s.setFlash(w, "issue-transferido")
	http.Redirect(w, r, vbase.IssueBase(destRef, res.Issue.Number), http.StatusSeeOther)
}

func (s *Server) auditIssueTransfer(ctx context.Context, r *http.Request, from, to vbase.ProjectRef, fromN, toN int, actor authz.Actor) {
	s.audit.Log(ctx, audit.Event{
		OrgID: &from.Org.ID, Action: audit.IssueTransferred, ResourceKind: "issue", IP: clientIP(r),
		ResourceID: from.Org.Slug + "/" + from.Project.Slug + "#" + strconv.Itoa(fromN),
		Detail:     map[string]any{"destino": to.Org.Slug + "/" + to.Project.Slug + "#" + strconv.Itoa(toN)},
	}.By(actor))
}

// transferErrFlash traduce los errores de la transferencia.
func transferErrFlash(err error) string {
	switch {
	case errors.Is(err, issues.ErrTransferSame):
		return "issue-transfer-mismo"
	case errors.Is(err, issues.ErrTransferProject):
		return "issue-transfer-proyecto"
	case errors.Is(err, issues.ErrTransferred):
		return "issue-transfer-hecho"
	case errors.Is(err, issues.ErrTransferChanged):
		return "issue-transfer-cambio"
	}
	return ""
}
