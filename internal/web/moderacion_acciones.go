package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Ocultar un proyecto, vaciar un perfil y retirar el diseño, o la imagen y los textos, de una organización desde la cola de la instalación (internal/accounts/moderacion_acciones.go).

func init() {
	vbase.AuditLabels["moderation.project.hide"] = "Ocultó un proyecto por moderación"
	vbase.AuditLabels["moderation.profile.blank"] = "Vació un perfil por moderación"
	vbase.AuditLabels["moderation.writings.hide"] = "Ocultó lo que escribió una cuenta suspendida"
	vbase.AuditLabels["moderation.org.design.blank"] = "Retiró el diseño de una organización por moderación"
	vbase.AuditLabels["moderation.org.page.blank"] = "Retiró la imagen y los textos de una organización por moderación"
	vbase.AuditLabels["moderation.project.text.blank"] = "Retiró la descripción y los temas de un proyecto por moderación"
	vbase.AuditLabels["moderation.list.blank"] = "Retiró el nombre y la descripción de una lista por moderación"
	vbase.AuditLabels["moderation.collection.blank"] = "Retiró el nombre y la descripción de una colección por moderación"
	vbase.AuditLabels["moderation.undo"] = "Deshizo una acción de moderación"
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
		s.finish(w, r, "/moderacion", errString("No encontramos ese proyecto. Escríbelo como organización/proyecto."), "")
		return
	}
	err := s.accounts.HideProject(r.Context(), c, p, formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Proyecto oculto: quedó en privado y no se puede volver a abrir hasta que lo deshagas.")
}

func (s *Server) blankProjectTextPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ok := s.projectByAddress(r.Context(), formVal(r, "proyecto"))
	if !ok {
		s.finish(w, r, "/moderacion", errString("No encontramos ese proyecto. Escríbelo como organización/proyecto."), "")
		return
	}
	err := s.accounts.BlankProjectText(r.Context(), c, p, formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Descripción, temas y sitio retirados. Se guardan y vuelven si lo deshaces.")
}

// blankListPost retira los textos de la lista o la colección que haya en la dirección escrita.
func (s *Server) blankListPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	_, path := s.localAddress(formVal(r, "direccion"))
	part := strings.Split(strings.Trim(path, "/"), "/")
	err := error(errString("No encontramos esa lista o colección. Copia su dirección de la barra del navegador."))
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
	s.finish(w, r, "/moderacion", err, "Nombre y descripción retirados. Se guardan y vuelven si lo deshaces.")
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
	s.finish(w, r, "/moderacion", err, "Perfil de @"+u.Handle+" vaciado. Lo que había se guarda y vuelve si lo deshaces.")
}

func (s *Server) blankOrgDesignPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.BlankOrgDesign(r.Context(), c, formVal(r, "organizacion"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Diseño de "+org.Slug+" retirado. Se guarda y vuelve si lo deshaces.")
}

func (s *Server) blankOrgPagePost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.BlankOrgPage(r.Context(), c, formVal(r, "organizacion"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Imagen y textos de "+org.Slug+" retirados. Se guardan y vuelven si lo deshaces.")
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
	s.finish(w, r, "/moderacion", s.accounts.UndoModeration(r.Context(), c, id), "Acción deshecha.")
}
