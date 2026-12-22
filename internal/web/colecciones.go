package web

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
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

// CollectionVM es una colección en una lista.
type CollectionVM struct {
	Href, Title, Description string
	Owner, OwnerHref         string
	N                        int
	Empty                    bool // sin proyectos que mostrar (solo la ven quienes la curan)
}

// OwnerOpt es un lugar donde alguien puede crear colecciones.
type OwnerOpt struct{ Value, Label string }

// collectionOwners son los lugares donde puede curar colecciones: la instalación (administración) y las organizaciones que posee.
func (s *Server) collectionOwners(ctx context.Context, u *store.User) []OwnerOpt {
	if u == nil {
		return nil
	}
	var out []OwnerOpt
	if u.IsInstanceAdmin {
		out = append(out, OwnerOpt{Value: "", Label: "La instalación (administración)"})
	}
	if ms, err := s.q.ListOrgsForUser(ctx, u.ID); err == nil {
		for _, m := range ms {
			if !s.authz.Can(ctx, authz.ActorOf(*u), authz.OrgSettings, authz.OrgRes(m.ID)) {
				continue
			}
			// Una privada no puede tener colecciones (SaveCollection): no se ofrece para fallar al enviar.
			if org, err := s.q.GetOrg(ctx, m.ID); err == nil && !org.Private {
				out = append(out, OwnerOpt{Value: m.Slug, Label: m.Name})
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

func collectionVM(c community.Collection) CollectionVM {
	v := CollectionVM{Href: "/colecciones/" + c.Slug, Title: c.Title, Description: c.Description, N: c.N, Empty: c.N == 0}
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

// visibleCollections son las colecciones que ve quien mira (collectionShown).
func (s *Server) visibleCollections(ctx context.Context, u *store.User) []CollectionVM {
	cs, err := s.com.Collections(ctx)
	if err != nil {
		return nil
	}
	var out []CollectionVM
	for _, c := range cs {
		if !s.collectionShown(ctx, u, c) {
			continue
		}
		out = append(out, collectionVM(c))
	}
	return out
}

// CollectionsVM es la lista de colecciones.
type CollectionsVM struct {
	Page
	Rows      []CollectionVM
	CanCreate bool
}

func (s *Server) collectionsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	vm := CollectionsVM{Rows: s.visibleCollections(ctx, up), CanCreate: len(s.collectionOwners(ctx, up)) > 0}
	vm.Page = s.liteUser(w, r, up, "inicio", "Colecciones", Crumb{Label: "Colecciones"})
	vm.Meta = s.metaSite(up, "Colecciones en jighub", "Listas de proyectos públicos de jig elegidas a mano por la administración de la instalación o por una organización.", "/colecciones", len(vm.Rows) == 0)
	s.render(w, r, http.StatusOK, collectionsPageView(vm))
}

// CollectionPageVM es una colección con sus proyectos.
type CollectionPageVM struct {
	Page
	C        CollectionVM
	Cards    []CardVM
	Hidden   int // proyectos guardados que hoy no se muestran
	CanEdit  bool
	EditHref string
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
	vm := CollectionPageVM{C: collectionVM(c), CanEdit: can, Hidden: c.Total - c.N}
	if can {
		vm.EditHref = "/colecciones/" + c.Slug + "/editar"
	}
	vm.Page = s.liteUser(w, r, up, "inicio", c.Title, Crumb{Label: "Colecciones", Href: "/colecciones"}, Crumb{Label: c.Title})
	mdesc := c.Description
	if mdesc == "" {
		mdesc = "Colección de " + countLabel(c.N, "proyecto público", "proyectos públicos") + " de jig, elegida a mano."
	}
	vm.Meta = s.metaSite(up, c.Title+" en jighub", mdesc, "/colecciones/"+c.Slug, c.N == 0)
	ids, _ := s.com.CollectionProjects(ctx, c.ID)
	cards, _ := s.com.CardsOf(ctx, ids)
	pos := map[uuid.UUID]int{}
	for i, id := range ids {
		pos[id] = i
	}
	sort.SliceStable(cards, func(i, j int) bool { return pos[cards[i].Project.ID] < pos[cards[j].Project.ID] })
	vm.Cards = cardVMs(cards)
	s.render(w, r, http.StatusOK, collectionPageView(vm))
}

// CollectionFormVM es el formulario de crear o editar una colección.
type CollectionFormVM struct {
	Page
	Edit        bool
	Slug        string
	Title       string
	Description string
	Where       string
	Owners      []OwnerOpt
	Projects    string
	Errors      []ui.FormError
	Action      string
	Back        string
}

func (s *Server) collectionForm(w http.ResponseWriter, r *http.Request, u store.User, vm CollectionFormVM, status int) {
	title := "Nueva colección"
	if vm.Edit {
		title = "Editar " + vm.Title
	}
	vm.Page = s.pageFor(w, r, u, title, "inicio", Crumb{Label: "Colecciones", Href: "/colecciones"}, Crumb{Label: title})
	s.render(w, r, status, collectionFormPage(vm))
}

func (s *Server) collectionNew(w http.ResponseWriter, r *http.Request, u store.User) {
	owners := s.collectionOwners(r.Context(), &u)
	if len(owners) == 0 {
		s.fail(w, r, http.StatusForbidden, "No curas ninguna colección", "Las colecciones las crean la administración de la instalación y los dueños de una organización pública.")
		return
	}
	s.collectionForm(w, r, u, CollectionFormVM{Owners: owners, Where: owners[0].Value, Action: "/colecciones", Back: "/colecciones"}, http.StatusOK)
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
	vm := CollectionFormVM{Owners: owners, Title: formVal(r, "titulo"), Description: formVal(r, "descripcion"), Where: formVal(r, "donde"),
		Slug: formVal(r, "direccion"), Projects: r.PostFormValue("proyectos"), Action: "/colecciones", Back: "/colecciones"}
	var orgID *uuid.UUID
	allowed := false
	for _, o := range owners {
		if o.Value == vm.Where {
			allowed = true
		}
	}
	if !allowed {
		s.fail(w, r, http.StatusForbidden, "No curas colecciones ahí", "Solo la administración de la instalación y los dueños de una organización crean colecciones.")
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
	s.finish(w, r, "/colecciones/"+c.Slug, nil, "Colección creada.")
}

// collectionFail vuelve a pintar el formulario con lo escrito y el error junto al campo.
func (s *Server) collectionFail(w http.ResponseWriter, r *http.Request, u store.User, vm CollectionFormVM, err error) {
	if !community.IsUser(err) {
		s.finish(w, r, vm.Back, err, "")
		return
	}
	field := "c-titulo"
	switch msg := err.Error(); {
	case strings.Contains(msg, "descripción"):
		field = "c-desc"
	case strings.Contains(msg, "dirección"):
		field = "c-dir"
	case strings.Contains(msg, "proyecto"), strings.Contains(msg, "«"):
		field = "c-proy"
	}
	vm.Errors = []ui.FormError{{FieldID: field, Message: err.Error()}}
	s.collectionForm(w, r, u, vm, http.StatusUnprocessableEntity)
}

func (s *Server) editableCollection(w http.ResponseWriter, r *http.Request, u store.User) (community.Collection, bool) {
	c, err := s.com.CollectionBySlug(r.Context(), r.PathValue("slug"))
	if err != nil || !s.collectionShown(r.Context(), &u, c) { // la que no se ve no se delata con un 403
		s.notFound(w, r)
		return c, false
	}
	if !s.canManageCollection(r.Context(), &u, c) {
		s.fail(w, r, http.StatusForbidden, "Esa colección no es tuya", "La curan la administración de la instalación o los dueños de su organización.")
		return c, false
	}
	return c, true
}

func (s *Server) collectionEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok {
		return
	}
	refs, _ := s.com.CollectionRefs(r.Context(), c.ID)
	s.collectionForm(w, r, u, CollectionFormVM{Edit: true, Slug: c.Slug, Title: c.Title, Description: c.Description, Projects: strings.Join(refs, "\n"),
		Action: "/colecciones/" + c.Slug + "/editar", Back: "/colecciones/" + c.Slug}, http.StatusOK)
}

func (s *Server) collectionUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	vm := CollectionFormVM{Edit: true, Slug: c.Slug, Title: formVal(r, "titulo"), Description: formVal(r, "descripcion"), Projects: r.PostFormValue("proyectos"),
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
	s.finish(w, r, vm.Back, nil, "Colección guardada.")
}

func (s *Server) collectionDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	c, ok := s.editableCollection(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/colecciones", s.com.DeleteCollection(r.Context(), c.ID), "Colección «"+c.Title+"» borrada.")
}
