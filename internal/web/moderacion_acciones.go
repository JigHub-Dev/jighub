package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Ocultar un proyecto, vaciar un perfil y retirar el diseño, o la imagen y los textos, de una organización desde la cola de la instalación (internal/accounts/moderacion_acciones.go).

func init() {
	vbase.AuditText("moderation.project.hide", textos.OrgDAuditProjectHide)
	vbase.AuditText("moderation.profile.blank", textos.OrgDAuditProfileBlank)
	vbase.AuditText("moderation.writings.hide", textos.OrgDAuditWritingsHide)
	vbase.AuditText("moderation.org.design.blank", textos.OrgDAuditDesignBlank)
	vbase.AuditText("moderation.org.page.blank", textos.OrgDAuditOrgPageBlank)
	vbase.AuditText("moderation.project.text.blank", textos.OrgDAuditProjTextBlank)
	vbase.AuditText("moderation.list.blank", textos.OrgDAuditListBlank)
	vbase.AuditText("moderation.collection.blank", textos.OrgDAuditCollectionBl)
	vbase.AuditText("moderation.undo", textos.OrgDAuditModerationUndo)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /moderacion/ocultar-proyecto", s.adminOnly(s.hideProjectPost))
		g.HandleFunc("POST /moderacion/retirar-textos-proyecto", s.adminOnly(s.blankProjectTextPost))
		g.HandleFunc("POST /moderacion/retirar-lista", s.adminOnly(s.blankListPost))
		g.HandleFunc("POST /moderacion/vaciar-perfil", s.adminOnly(s.blankProfilePost))
		g.HandleFunc("POST /moderacion/vaciar-diseno", s.adminOnly(s.blankOrgDesignPost))
		g.HandleFunc("POST /moderacion/vaciar-pagina-org", s.adminOnly(s.blankOrgPagePost))
		g.HandleFunc("POST /moderacion/acciones/{id}/deshacer", s.adminOnly(s.undoModerationPost))
	})
}

// projectByAddress busca «organización/proyecto», con o sin la dirección de la instalación delante.
func (s *Server) projectByAddress(ctx context.Context, address string) (store.Project, bool) {
	_, path := s.localAddress(address)
	if path == "" {
		path = address
	}
	part := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	if len(part) < 2 {
		return store.Project{}, false
	}
	org, err := s.q.GetOrgBySlug(ctx, strings.ToLower(part[0]))
	if err != nil {
		return store.Project{}, false
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: strings.ToLower(part[1])})
	return p, err == nil
}

func (s *Server) hideProjectPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ok := s.projectByAddress(r.Context(), formVal(r, "proyecto"))
	if !ok {
		s.finish(w, r, "/moderacion", errString(textos.OrgDNoProjectByAddress.T(r.Context())), "")
		return
	}
	err := s.accounts.HideProject(r.Context(), c, p, formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, textos.OrgDProjectHidden.T(r.Context()))
}

func (s *Server) blankProjectTextPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ok := s.projectByAddress(r.Context(), formVal(r, "proyecto"))
	if !ok {
		s.finish(w, r, "/moderacion", errString(textos.OrgDNoProjectByAddress.T(r.Context())), "")
		return
	}
	err := s.accounts.BlankProjectText(r.Context(), c, p, formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, textos.OrgDProjTextRemoved.T(r.Context()))
}

// blankListPost retira los textos de la lista o la colección que haya en la dirección escrita.
func (s *Server) blankListPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	_, path := s.localAddress(formVal(r, "direccion"))
	part := strings.Split(strings.Trim(path, "/"), "/")
	err := error(errString(textos.OrgDNoListByAddress.T(ctx)))
	switch {
	case len(part) == 2 && part[0] == "colecciones":
		if col, ferr := s.com.CollectionBySlug(ctx, part[1]); ferr == nil {
			err = s.accounts.BlankCollection(ctx, c, col.ID, formVal(r, "motivo"))
		}
	case len(part) == 4 && part[2] == "listas":
		if l, ok := s.listAt(ctx, part[0], part[1], part[3]); ok {
			err = s.accounts.BlankList(ctx, c, l.ID, formVal(r, "motivo"))
		}
	}
	s.finish(w, r, "/moderacion", err, textos.OrgDListTextRemoved.T(ctx))
}

// listAt es la lista slug de la cuenta (where «u») o de la organización (where «orgs») name.
func (s *Server) listAt(ctx context.Context, where, name, slug string) (community.ProjectList, bool) {
	var owner community.Owner
	switch where {
	case "u":
		who, err := s.userByHandle(ctx, name)
		if err != nil {
			return community.ProjectList{}, false
		}
		owner = community.UserOwner(who.ID)
	case "orgs":
		org, err := s.q.GetOrgBySlug(ctx, strings.ToLower(name))
		if err != nil {
			return community.ProjectList{}, false
		}
		owner = community.OrgOwner(org.ID)
	default:
		return community.ProjectList{}, false
	}
	l, err := s.com.ListBySlug(ctx, owner, slug)
	return l, err == nil
}

func (s *Server) blankProfilePost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.BlankProfile(r.Context(), c, formVal(r, "cuenta"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, textos.OrgDProfileCleared.T(r.Context(), u.Handle))
}

func (s *Server) blankOrgDesignPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.BlankOrgDesign(r.Context(), c, formVal(r, "organizacion"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, textos.OrgDDesignTaken.T(r.Context(), org.Slug))
}

func (s *Server) blankOrgPagePost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.BlankOrgPage(r.Context(), c, formVal(r, "organizacion"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, textos.OrgDOrgPageTaken.T(r.Context(), org.Slug))
}

func (s *Server) undoModerationPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/moderacion", s.accounts.UndoModeration(r.Context(), c, id), textos.OrgDActionUndone.T(r.Context()))
}
