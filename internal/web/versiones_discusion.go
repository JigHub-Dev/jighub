package web

import (
	"context"
	"errors"
	"jighub/internal/auth"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Como en las releases de GitHub: la ficha de una versión publicada admite reacciones (las de la conversación, con sus
// permisos, topes, bloqueos y moderación) y quien mantiene abre su discusión de anuncio. Un borrador no tiene ninguna de las dos.

func (s *Server) registerVersionDiscusion(p *http.ServeMux) {
	const v = "/{org}/{proj}/versiones/{tag}"
	p.HandleFunc("POST "+v+"/reaccion", s.project(s.writer(authz.ProjectComment, s.relReact)))
	p.HandleFunc("POST "+v+"/discusion", s.project(s.writer(authz.ProjectSettings, s.relDiscuss)))
}

func releaseSubject(ref vbase.ProjectRef, tag string) conv.Subject {
	return conv.Subject{Project: convProject(ref), Kind: conv.ReleaseKind, Key: tag}
}

func (s *Server) canAnnounce(ctx context.Context, u *store.User, ref vbase.ProjectRef) bool {
	return ref.Project.DiscussionsOn && s.canModerate(ctx, u, ref)
}

// relSocial lee las reacciones y la discusión de la ficha. Un fallo al leer deja la ficha sin ellas.
func (s *Server) relSocial(r *http.Request, ref vbase.ProjectRef, u *store.User, pg vbase.Page, rel releases.Release) vcodigo.RelSocial {
	ctx := r.Context()
	out := vcodigo.RelSocial{CanAnnounce: s.canAnnounce(ctx, u, ref)}
	if rel.Draft {
		return out
	}
	mod := s.canModerate(ctx, u, ref)
	cv, err := s.conv.Load(ctx, releaseSubject(ref, rel.Tag), s.viewerOf(ctx, ref, u, mod))
	if err != nil {
		s.logErr(r, err)
	} else if cv.Description.Hidden == nil {
		can := u != nil && (cv.Lock == nil || cv.Moderator) && s.can(ctx, u, authz.ProjectComment, ref)
		out.Talk = vbase.ChangeVM{Page: pg, Base: ref.Base() + "/versiones/" + rel.Tag, X: vbase.ChangeConv{Conv: cv, CanComment: can, Emojis: conv.Emojis}}
		out.Reactions = cv.Description
	}
	if !ref.Project.DiscussionsOn {
		return out
	}
	d, err := s.com.ReleaseDiscussion(ctx, ref.Project.ID, rel.ID)
	switch {
	case err != nil:
		s.logErr(r, err)
	case d == nil:
		out.CanOpen = out.CanAnnounce
	case !d.Hidden || mod:
		out.Number, out.Hidden = int(d.Number), d.Hidden
	}
	return out
}

func (s *Server) relReact(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil || rel.Draft {
		s.notFound(w, r)
		return
	}
	id, err := s.conv.EnsureDescriptionID(ctx, releaseSubject(ref, rel.Tag))
	if err == nil {
		_, err = s.conv.ToggleReaction(ctx, id, u.ID, r.FormValue("emoji"))
	}
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	s.done(w, r, ref, "", "reacciones")
}

// openReleaseDiscussion abre la discusión de anuncio de una versión publicada, a nombre de u. Quien llama ya miró que u
// mantiene el proyecto (canAnnounce). Devuelve su número.
func (s *Server) openReleaseDiscussion(ctx context.Context, ref vbase.ProjectRef, u store.User, rel releases.Release) (int, error) {
	if rel.Draft {
		return 0, comTextErr{errString(textos.EntregaEBorradorSinDiscusion.En(idioma.ES)), textos.EntregaEBorradorSinDiscusion}
	}
	sub := conv.Subject{Project: convProject(ref), Kind: "discussion"}
	opening, err := conv.ReadOpening(ctx, community.ReleaseDiscussionText)
	if err != nil {
		return 0, err
	}
	d, err := s.com.OpenReleaseDiscussion(ctx, community.NewDiscussion{Project: ref.Project, Author: u, Title: community.ReleaseDiscussionTitle(rel.Title, rel.Tag),
		IsMaintainer: s.canModerate(ctx, &u, ref), BodyBytes: len(community.ReleaseDiscussionText), Release: rel.ID,
		// El texto entra con la discusión, y quien la abre la sigue.
		InTx: func(ctx context.Context, q *store.Queries, d store.Discussion) error {
			sub.Key = strconv.Itoa(int(d.Number))
			return s.conv.OpenIn(ctx, q, sub, convActor(u), opening)
		}})
	if err != nil {
		return 0, comErr(err)
	}
	s.conv.Announce(ctx, discussionSubject(ref, d.Number), convActor(u), conv.OccurredDiscussionOpened)
	return int(d.Number), nil
}

// announceOnPublish es la casilla «Abrir discusión de esta versión» al publicar. La versión ya está publicada: si la discusión
// no se puede abrir, se dice y se puede intentar después desde la ficha.
func (s *Server) announceOnPublish(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, rel releases.Release) {
	if r.FormValue("discusion") != "1" || !s.canAnnounce(r.Context(), &u, ref) {
		return
	}
	if _, err := s.openReleaseDiscussion(r.Context(), ref, u, rel); err != nil {
		why := textos.EntregaEEsFalloNuestro.T(r.Context())
		if isUserFacing(err) {
			why = auth.Mensaje(r.Context(), err)
		} else {
			s.logErr(r, err)
		}
		s.avisoSet(w, "aviso", textos.EntregaEDiscusionNoSeAbrio.T(r.Context(), why))
	}
}

func (s *Server) relDiscuss(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil || (rel.Draft && !s.can(ctx, &u, authz.ProjectLand, ref)) || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.EntregaEDiscusionLaAbre.T(ctx), textos.EntregaEAgentesNo.T(ctx))
		return
	}
	n, err := s.openReleaseDiscussion(ctx, ref, u, rel)
	if err != nil {
		s.finish(w, r, ref.Base()+"/versiones/"+rel.Tag, err, "")
		return
	}
	s.avisoSet(w, "ok", textos.EntregaEDiscusionAbierta.T(ctx))
	http.Redirect(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(n), http.StatusSeeOther)
}

// loadDiscussionRelease pone en una discusión el enlace a la versión que anuncia. A quien no puede ver la versión no se le
// nombra.
func (s *Server) loadDiscussionRelease(r *http.Request, vm *vbase.DiscussionVM, u *store.User) {
	rel, err := s.q.GetDiscussionRelease(r.Context(), vm.D.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.logErr(r, err)
		return
	}
	if rel.State != "published" && !s.can(r.Context(), u, authz.ProjectLand, vm.Ref) {
		return
	}
	vm.ReleaseTag, vm.ReleaseHref = rel.Tag, vm.Ref.Base()+"/versiones/"+rel.Tag
}
