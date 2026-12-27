package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// Colecciones de proyectos (docs/COMUNIDAD-WEB.md). Se llega desde Organizaciones y desde el perfil de quien las cura.

func (s *Server) registerColecciones(g *http.ServeMux) {
	g.HandleFunc("GET /colecciones", s.collectionsPage)
	g.HandleFunc("GET /colecciones/nueva", s.needUser(s.collectionNew))
	g.HandleFunc("POST /colecciones", s.needUser(s.collectionCreate))
	g.HandleFunc("GET /colecciones/{slug}", s.collectionPage)
	g.HandleFunc("GET /colecciones/{slug}/editar", s.needUser(s.collectionEdit))
	g.HandleFunc("POST /colecciones/{slug}/editar", s.needUser(s.collectionUpdate))
	g.HandleFunc("POST /colecciones/{slug}/borrar", s.needUser(s.collectionDelete))
}

// ---------- colecciones ----------

// collectionOwners son los lugares donde puede curar colecciones: la instalación (administración) y las organizaciones que posee.
func (s *Server) collectionOwners(ctx context.Context, u *store.User) []vcomunidad.OwnerOpt {
	if u == nil {
		return nil
	}
	var out []vcomunidad.OwnerOpt
	if u.IsInstanceAdmin {
		out = append(out, vcomunidad.OwnerOpt{Value: "", Label: textos.ComunidadGenteColeccionInstalacion.T(ctx)})
	}
	if ms, err := s.q.ListOrgsForUser(ctx, u.ID); err == nil {
		for _, m := range ms {
			if !s.authz.Can(ctx, authz.ActorOf(*u), authz.OrgSettings, authz.OrgRes(m.ID)) {
				continue
			}
			// Una privada no puede tener colecciones (SaveCollection): no se ofrece para fallar al enviar.
			if org, err := s.q.GetOrg(ctx, m.ID); err == nil && !org.Private {
				out = append(out, vcomunidad.OwnerOpt{Value: m.Slug, Label: m.Name})
			}
		}
	}
	return out
}

func (s *Server) canManageCollection(ctx context.Context, u *store.User, c community.Collection) bool {
	if u == nil {
		return false
	}
	if u.IsInstanceAdmin {
		return true
	}
	return c.OrgID != nil && s.authz.Can(ctx, authz.ActorOf(*u), authz.OrgSettings, authz.OrgRes(*c.OrgID))
}

func collectionVM(c community.Collection) vbase.CollectionVM {
	v := vbase.CollectionVM{Href: "/colecciones/" + c.Slug, Title: c.Title, Description: c.Description, N: c.N, Empty: c.N == 0}
	if c.OrgID != nil {
		v.Owner, v.OwnerHref = c.OrgSlug, "/"+c.OrgSlug
	}
	return v
}

// collectionShown dice si la colección existe para quien mira: la que tiene proyectos que mostrar y cuya organización se ve (la
// suspensión hace privada una organización sin quitarle sus colecciones); las demás, solo quienes las curan.
func (s *Server) collectionShown(ctx context.Context, u *store.User, c community.Collection) bool {
	if c.N > 0 && (c.OrgID == nil || s.orgShown(ctx, store.Organization{ID: *c.OrgID}, u)) {
		return true
	}
	return s.canManageCollection(ctx, u, c)
}

// visibleCollections es readableCollections para quien las enseña de adorno: si no se pueden leer, ninguna.
func (s *Server) visibleCollections(ctx context.Context, u *store.User) []vbase.CollectionVM {
	out, err := s.readableCollections(ctx, u)
	if err != nil {
		slog.WarnContext(ctx, "colecciones: no se pudieron leer", "error", err)
	}
	return out
}

// readableCollections son las colecciones que ve quien mira (collectionShown).
func (s *Server) readableCollections(ctx context.Context, u *store.User) ([]vbase.CollectionVM, error) {
	cs, err := s.com.Collections(ctx)
	if err != nil {
		return nil, err
	}
	var out []vbase.CollectionVM
	for _, c := range cs {
		if !s.collectionShown(ctx, u, c) {
			continue
		}
		out = append(out, collectionVM(c))
	}
	return out, nil
}

// collectionsOfOrg son las de visibleCollections cuyo dueño está en owner: se descartan las ajenas antes de mirar su permiso.
func (s *Server) collectionsOfOrg(ctx context.Context, u *store.User, owner string) []vbase.CollectionVM {
	cs, err := s.com.Collections(ctx)
	if err != nil {
		return nil
	}
	var out []vbase.CollectionVM
	for _, c := range cs {
		if vm := collectionVM(c); vm.OwnerHref == owner && s.collectionShown(ctx, u, c) {
			out = append(out, vm)
		}
	}
	return out
}

func (s *Server) collectionsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	rows, err := s.readableCollections(ctx, up)
	if err != nil {
		slog.ErrorContext(ctx, "colecciones: no se pudieron leer", "error", err)
	}
	vm := vcomunidad.CollectionsVM{Rows: rows, Unread: err != nil, CanCreate: len(s.collectionOwners(ctx, up)) > 0}
	vm.Page = s.liteUser(w, r, up, "inicio", textos.ComunidadGenteColecciones.T(ctx), vbase.Crumb{Label: textos.ComunidadGenteColecciones.T(ctx)})
	vm.Meta = s.metaSite(ctx, up, textos.ComunidadGenteColeccionesJighub.T(ctx), textos.ComunidadGenteColeccionesMeta.T(ctx), "/colecciones", len(vm.Rows) == 0)
	s.render(w, r, http.StatusOK, vcomunidad.CollectionsPageView(vm))
}

func (s *Server) collectionPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	c, err := s.com.CollectionBySlug(ctx, r.PathValue("slug"))
	if err != nil || !s.collectionShown(ctx, up, c) {
		s.notFound(w, r)
		return
	}
	can := s.canManageCollection(ctx, up, c)
	vm := vcomunidad.CollectionPageVM{C: collectionVM(c), CanEdit: can, Hidden: c.Total - c.N}
	if can {
		vm.EditHref = "/colecciones/" + c.Slug + "/editar"
	}
	vm.Page = s.liteUser(w, r, up, "inicio", c.Title, vbase.Crumb{Label: textos.ComunidadGenteColecciones.T(ctx), Href: "/colecciones"}, vbase.Crumb{Label: c.Title})
	mdesc := c.Description
	if mdesc == "" {
		mdesc = textos.ComunidadGenteColeccionMeta.T(ctx, textos.ComunidadGenteProyectosPublicos.T(ctx, c.N))
	}
	vm.Meta = s.metaSite(ctx, up, textos.ComunidadGenteEnJighub.T(ctx, c.Title), mdesc, "/colecciones/"+c.Slug, c.N == 0)
	ids, err := s.com.CollectionProjects(ctx, c.ID)
	var cards []community.Card
	if err == nil {
		cards, err = s.com.CardsOf(ctx, ids)
	}
	if err != nil {
		slog.ErrorContext(ctx, "colecciones: no se pudieron leer sus proyectos", "coleccion", c.Slug, "error", err)
		vm.Unread = true
	}
	pos := map[uuid.UUID]int{}
	for i, id := range ids {
		pos[id] = i
	}
	sort.SliceStable(cards, func(i, j int) bool { return pos[cards[i].Project.ID] < pos[cards[j].Project.ID] })
	vm.Cards = cardVMsIn(ctx, cards)
	s.render(w, r, http.StatusOK, vcomunidad.CollectionPageView(vm))
}

func (s *Server) collectionForm(w http.ResponseWriter, r *http.Request, u store.User, vm vcomunidad.CollectionFormVM, status int) {
	title := textos.ComunidadGenteColeccionNueva.T(r.Context())
	if vm.Edit {
		title = textos.ComunidadGenteColeccionEditarX.T(r.Context(), vm.Title)
	}
	vm.Page = s.pageFor(w, r, u, title, "inicio", vbase.Crumb{Label: textos.ComunidadGenteColecciones.T(r.Context()), Href: "/colecciones"}, vbase.Crumb{Label: title})
	s.render(w, r, status, vcomunidad.CollectionFormPage(vm))
}

func (s *Server) collectionNew(w http.ResponseWriter, r *http.Request, u store.User) {
	owners := s.collectionOwners(r.Context(), &u)
	if len(owners) == 0 {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadGenteColeccionNinguna.T(r.Context()), textos.ComunidadGenteColeccionQuien.T(r.Context()))
		return
	}
	s.collectionForm(w, r, u, vcomunidad.CollectionFormVM{Owners: owners, Where: owners[0].Value, Action: "/colecciones", Back: "/colecciones"}, http.StatusOK)
}

// parseRefs separa las líneas `org/proyecto` del campo de proyectos (también admite comas).
func parseRefs(text string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) collectionCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	owners := s.collectionOwners(ctx, &u)
	vm := vcomunidad.CollectionFormVM{Owners: owners, Title: formVal(r, "titulo"), Description: formVal(r, "descripcion"), Where: formVal(r, "donde"),
		Slug: formVal(r, "direccion"), Projects: r.PostFormValue("proyectos"), Action: "/colecciones", Back: "/colecciones"}
	var orgID *uuid.UUID
	allowed := false
	for _, o := range owners {
		if o.Value == vm.Where {
			allowed = true
		}
	}
	if !allowed {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadGenteColeccionNoAhi.T(ctx), textos.ComunidadGenteColeccionSoloAdmin.T(ctx))
		return
	}
	if vm.Where != "" {
		org, err := s.q.GetOrgBySlug(ctx, vm.Where)
		if err != nil {
			s.notFound(w, r)
			return
		}
		orgID = &org.ID
	}
	c, err := s.com.SaveCollection(ctx, community.Collection{Slug: vm.Slug, Title: vm.Title, Description: vm.Description, OrgID: orgID}, parseRefs(vm.Projects), u.ID)
	if err != nil {
		s.collectionFail(w, r, u, vm, err)
		return
	}
	s.finish(w, r, "/colecciones/"+c.Slug, nil, textos.ComunidadGenteColeccionCreada.T(ctx))
}

// collectionFail vuelve a pintar el formulario con lo escrito y el error junto al campo.
func (s *Server) collectionFail(w http.ResponseWriter, r *http.Request, u store.User, vm vcomunidad.CollectionFormVM, err error) {
	if !community.IsUser(err) {
		s.finish(w, r, vm.Back, err, "")
		return
	}
	field := "c-titulo"
	switch msg := err.Error(); {
	case strings.Contains(msg, "descripción"): // idioma: no (se compara con el error en español)
		field = "c-desc"
	case strings.Contains(msg, "dirección"): // idioma: no (se compara con el error en español)
		field = "c-dir"
	case strings.Contains(msg, "proyecto"), strings.Contains(msg, "«"):
		field = "c-proy"
	}
	vm.Errors = []ui.FormError{{FieldID: field, Message: idioma.Mensaje(r.Context(), err)}}
	s.collectionForm(w, r, u, vm, http.StatusUnprocessableEntity)
}

func (s *Server) editableCollection(w http.ResponseWriter, r *http.Request, u store.User) (community.Collection, bool) {
	c, err := s.com.CollectionBySlug(r.Context(), r.PathValue("slug"))
	if err != nil || !s.collectionShown(r.Context(), &u, c) { // la que no se ve no se delata con un 403
		s.notFound(w, r)
		return c, false
	}
	if !s.canManageCollection(r.Context(), &u, c) {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadGenteColeccionAjena.T(r.Context()), textos.ComunidadGenteColeccionCuran.T(r.Context()))
		return c, false
	}
	return c, true
}

func (s *Server) collectionEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok {
		return
	}
	refs, err := s.com.CollectionRefs(r.Context(), c.ID)
	if err != nil { // un formulario sin ellos los borraría al guardar
		slog.ErrorContext(r.Context(), "colecciones: no se pudieron leer sus proyectos", "coleccion", c.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.ErrAColeccionNoEditar.T(r.Context()), textos.ErrARecarga.T(r.Context()))
		return
	}
	s.collectionForm(w, r, u, vcomunidad.CollectionFormVM{Edit: true, Slug: c.Slug, Title: c.Title, Description: c.Description, Projects: strings.Join(refs, "\n"),
		Action: "/colecciones/" + c.Slug + "/editar", Back: "/colecciones/" + c.Slug}, http.StatusOK)
}

func (s *Server) collectionUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	vm := vcomunidad.CollectionFormVM{Edit: true, Slug: c.Slug, Title: formVal(r, "titulo"), Description: formVal(r, "descripcion"), Projects: r.PostFormValue("proyectos"),
		Action: "/colecciones/" + c.Slug + "/editar", Back: "/colecciones/" + c.Slug}
	c.Title, c.Description = vm.Title, vm.Description
	if _, err := s.com.SaveCollection(r.Context(), c, parseRefs(vm.Projects), u.ID); err != nil {
		if errors.Is(err, community.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.collectionFail(w, r, u, vm, err)
		return
	}
	s.finish(w, r, vm.Back, nil, textos.ComunidadGenteColeccionGuardada.T(r.Context()))
}

func (s *Server) collectionDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/colecciones", s.com.DeleteCollection(r.Context(), c.ID), textos.ComunidadGenteColeccionBorrada.T(r.Context(), c.Title))
}
