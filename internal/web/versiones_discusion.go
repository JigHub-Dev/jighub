package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
)

// Como en las releases de GitHub: la ficha de una versión publicada admite reacciones (las de la conversación, con sus
// permisos, topes, bloqueos y moderación) y quien mantiene abre su discusión de anuncio. Un borrador no tiene ninguna de las dos.

// RelSocial son las reacciones y la discusión en la ficha de una versión.
type RelSocial struct {
	Talk      ChangeVM // lo que pide reactionsBar
	Reactions conv.Comment
	Number    int // la discusión de la versión que quien mira puede ver; 0 si no
	Hidden    bool
	// CanAnnounce: quien mira puede abrir discusiones de versiones en este proyecto. CanOpen: además, esta todavía no tiene.
	CanAnnounce, CanOpen bool
}

func (s *Server) registerVersionDiscusion(p *http.ServeMux) {
	const v = "/{org}/{proj}/versiones/{tag}"
	p.HandleFunc("POST "+v+"/reaccion", s.project(s.writer(authz.ProjectComment, s.relReact)))
	p.HandleFunc("POST "+v+"/discusion", s.project(s.writer(authz.ProjectSettings, s.relDiscuss)))
}

func releaseSubject(ref ProjectRef, tag string) conv.Subject {
	return conv.Subject{Project: convProject(ref), Kind: conv.ReleaseKind, Key: tag}
}

func (s *Server) canAnnounce(ctx context.Context, u *store.User, ref ProjectRef) bool {
	return ref.Project.DiscussionsOn && s.canModerate(ctx, u, ref)
}

// relSocial lee las reacciones y la discusión de la ficha. Un fallo al leer deja la ficha sin ellas.
func (s *Server) relSocial(r *http.Request, ref ProjectRef, u *store.User, pg Page, rel releases.Release) RelSocial {
	ctx := r.Context()
	out := RelSocial{CanAnnounce: s.canAnnounce(ctx, u, ref)}
	if rel.Draft {
		return out
	}
	mod := s.canModerate(ctx, u, ref)
	cv, err := s.conv.Load(ctx, releaseSubject(ref, rel.Tag), s.viewerOf(ctx, ref, u, mod))
	if err != nil {
		s.logErr(r, err)
	} else if cv.Description.Hidden == nil {
		can := u != nil && (cv.Lock == nil || cv.Moderator) && s.can(ctx, u, authz.ProjectComment, ref)
		out.Talk = ChangeVM{Page: pg, Base: ref.Base() + "/versiones/" + rel.Tag, X: ChangeConv{Conv: cv, CanComment: can, Emojis: conv.Emojis}}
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

func (s *Server) relReact(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
func (s *Server) openReleaseDiscussion(ctx context.Context, ref ProjectRef, u store.User, rel releases.Release) (int, error) {
	if rel.Draft {
		return 0, errString("Un borrador no tiene discusión: publica la versión primero.")
	}
	d, err := s.com.OpenReleaseDiscussion(ctx, community.NewDiscussion{Project: ref.Project, Author: u, Title: community.ReleaseDiscussionTitle(rel.Title, rel.Tag),
		IsMaintainer: s.canModerate(ctx, &u, ref), BodyBytes: len(community.ReleaseDiscussionText), Release: rel.ID})
	if err != nil {
		return 0, comErr(err)
	}
	// Quien la abre la sigue.
	if err := s.conv.AutoSubscribe(ctx, discussionSubject(ref, d.Number), u.ID, conv.ReasonAuthor); err != nil {
		slog.WarnContext(ctx, "quien abrió la discusión no quedó siguiéndola", "número", d.Number, "error", err)
	}
	if err := s.conv.SetDescription(conv.Charged(ctx), discussionSubject(ref, d.Number), convActor(u), community.ReleaseDiscussionText); err != nil {
		slog.ErrorContext(ctx, "la discusión de la versión se abrió sin texto", "número", d.Number, "error", err)
	}
	s.conv.Announce(ctx, discussionSubject(ref, d.Number), convActor(u), conv.OccurredDiscussionOpened)
	return int(d.Number), nil
}

// announceOnPublish es la casilla «Abrir discusión de esta versión» al publicar. La versión ya está publicada: si la discusión
// no se puede abrir, se dice y se puede intentar después desde la ficha.
func (s *Server) announceOnPublish(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, rel releases.Release) {
	if r.FormValue("discusion") != "1" || !s.canAnnounce(r.Context(), &u, ref) {
		return
	}
	if _, err := s.openReleaseDiscussion(r.Context(), ref, u, rel); err != nil {
		why := "es un fallo nuestro"
		if isUserFacing(err) {
			why = err.Error()
		} else {
			s.logErr(r, err)
		}
		s.avisoSet(w, "aviso", "La versión se publicó, pero la discusión no se abrió: "+why+". Puedes abrirla desde aquí.")
	}
}

func (s *Server) relDiscuss(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil || (rel.Draft && !s.can(ctx, &u, authz.ProjectLand, ref)) || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.fail(w, r, http.StatusForbidden, "La discusión de una versión la abre quien mantiene el proyecto", "Los agentes no la abren.")
		return
	}
	n, err := s.openReleaseDiscussion(ctx, ref, u, rel)
	if err != nil {
		s.finish(w, r, ref.Base()+"/versiones/"+rel.Tag, err, "")
		return
	}
	s.avisoSet(w, "ok", "Discusión abierta en los anuncios. Puedes completar su texto.")
	http.Redirect(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(n), http.StatusSeeOther)
}

// loadDiscussionRelease pone en una discusión el enlace a la versión que anuncia. A quien no puede ver la versión no se le
// nombra.
func (s *Server) loadDiscussionRelease(r *http.Request, vm *DiscussionVM, u *store.User) {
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
