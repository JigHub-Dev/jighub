package web

// Dependencias y sub-issues con issues de otros proyectos de la misma organización, en los mismos paneles («Dependencias»,
// «Padre» y «Sub-issues»): se escriben como `otro#12`. Servicio: internal/issues/cross.go. Guía: docs/ISSUES.md, «Relaciones entre proyectos».

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	for k, v := range map[string][2]string{
		"rel-otro-inexistente": {"aviso", "No existe ese issue en ese proyecto, o no tienes acceso."},
		"rel-otro-permiso":     {"aviso", "Para relacionar dos proyectos necesitas poder entrar cambios (triaje) en los dos."},
		"rel-otro-archivado":   {"aviso", "Un proyecto archivado no admite relaciones nuevas."},
		"rel-otro-tope":        {"aviso", "Un issue admite hasta 50 relaciones con otros proyectos."},
		"rel-otro-apagado":     {"aviso", "Los issues están apagados en uno de los dos proyectos."},
	} {
		flashTexts[k] = v
	}
}

// crossIssueRef lee `otro#12`: el proyecto y el número. Sin proyecto delante no es de otro proyecto.
func crossIssueRef(v string) (slug string, n int, ok bool) {
	slug, num, found := strings.Cut(strings.TrimSpace(v), "#")
	if !found || slug == "" {
		return "", 0, false
	}
	n, ok = issueRef(num)
	return slug, n, ok
}

// issueCross pone o quita la relación `rel` con un issue de otro proyecto y vuelve a `anchor`. Que se puede escribir en este ya
// lo miró s.writer; el otro, aquí, con el acceso de la petición.
func (s *Server) issueCross(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, i issues.Issue, rel, slug string, n int, remove bool, anchor string) {
	ctx := r.Context()
	back := func(err error, code string) { s.issueBack(w, r, ref, i, err, code, anchor) }
	if slug == ref.Project.Slug { // `este#12` es un issue de aquí
		back(s.issueSameProject(ctx, convProject(ref), i.Number, convActor(u), rel, n, remove), "rel-ok")
		return
	}
	dest, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: slug})
	destRef := vbase.ProjectRef{Org: ref.Org, Project: dest}
	if err != nil || !s.can(ctx, &u, authz.ProjectRead, destRef) {
		back(nil, "rel-otro-inexistente") // un proyecto que no se puede leer es como uno que no existe
		return
	}
	if !s.can(ctx, &u, authz.ProjectLand, destRef) {
		back(nil, "rel-otro-permiso")
		return
	}
	if blocked, err := s.com.BlockedInProject(ctx, dest.ID, u); err != nil || blocked {
		back(nil, "rel-otro-permiso")
		return
	}
	if remove {
		err = s.issues.Unrelate(ctx, convProject(ref), i.Number, convActor(u), rel, convProject(destRef), n)
	} else {
		err = s.issues.Relate(ctx, convProject(ref), i.Number, convActor(u), rel, convProject(destRef), n)
	}
	if errors.Is(err, issues.ErrSectionOff) { // puede ser el de enfrente: el aviso lo dice así
		back(nil, "rel-otro-apagado")
		return
	}
	back(err, "rel-ok")
}

// withRelationHistory intercala en la línea de tiempo los padres y bloqueos que ya no están y quien mira puede leer. No son
// entradas guardadas en la conversación: para los demás no existen.
func withRelationHistory(entries []conv.Entry, before []issues.DroppedRelation) []conv.Entry {
	for _, b := range before {
		kind := "parent_replaced"
		switch {
		case b.Block:
			kind = "cross_block_removed"
		case b.Removed:
			kind = "cross_parent_removed"
		}
		e := conv.Event{ID: -b.ID, Kind: kind, Actor: conv.Author{Kind: b.ActorKind, Name: b.Actor}, At: b.At,
			Data: map[string]any{"project": b.Project, "n": b.Number}}
		at := slices.IndexFunc(entries, func(x conv.Entry) bool { return x.At.After(b.At) })
		if at < 0 {
			at = len(entries)
		}
		entries = slices.Insert(entries, at, conv.Entry{At: b.At, Event: &e})
	}
	return entries
}

// issueSameProject es la relación `rel` cuando el issue escrito con su proyecto es de este mismo.
func (s *Server) issueSameProject(ctx context.Context, p conv.Project, number int, actor conv.Actor, rel string, n int, remove bool) error {
	switch {
	case rel == issues.RelParent && remove:
		return s.issues.ClearParentOf(ctx, p, n, actor, number)
	case rel == issues.RelParent:
		return s.issues.SetParent(ctx, p, number, actor, n)
	case rel == issues.RelSubIssue && remove:
		return s.issues.ClearParentOf(ctx, p, number, actor, n)
	case rel == issues.RelSubIssue:
		return s.issues.SetParent(ctx, p, n, actor, number)
	case rel == issues.RelBlocks && remove:
		return s.issues.RemoveBlocking(ctx, p, number, actor, n)
	case rel == issues.RelBlocks:
		return s.issues.AddBlocking(ctx, p, number, actor, n)
	case remove:
		return s.issues.RemoveBlocker(ctx, p, number, actor, n)
	}
	return s.issues.AddBlocker(ctx, p, number, actor, n)
}

// crossManage dice en cuáles de los proyectos relacionados puede escribir quien mira: solo ahí se ofrece quitar la relación.
func (s *Server) crossManage(ctx context.Context, ref vbase.ProjectRef, u *store.User, l issues.CrossList) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, r := range l {
		if _, seen := out[r.ProjectID]; seen {
			continue
		}
		p, err := s.q.ProjectByID(ctx, r.ProjectID)
		out[r.ProjectID] = err == nil && s.can(ctx, u, authz.ProjectLand, vbase.ProjectRef{Org: ref.Org, Project: p})
	}
	return out
}
