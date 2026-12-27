package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// README de perfil y elementos fijados (docs/COMUNIDAD-WEB.md, «Presentación del perfil»).
//
// Una sola fuente por cuenta: si existe el proyecto `perfil` de la cuenta, su README.md (versionado con @N) es el README del perfil y el
// campo guardado en la base se ignora; si no existe, se usa el campo. El proyecto `perfil` de una organización es el de la propia
// organización; el de una persona o un agente es el de la organización que se llama como ella y de la que es miembro.

const perfilProject = "perfil"

// ownOrg es la organización que se llama como la cuenta y de la que es miembro: la casa de su proyecto `perfil`.
func (s *Server) ownOrg(ctx context.Context, who store.User) (store.Organization, bool) {
	org, err := s.q.GetOrgBySlug(ctx, who.Handle)
	if err != nil {
		return store.Organization{}, false
	}
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: who.ID}); err != nil {
		return store.Organization{}, false
	}
	return org, true
}

// profileReadme devuelve el HTML del README según la regla de fuente, y el proyecto `perfil` si es la fuente.
func (s *Server) profileReadme(ctx context.Context, viewer *store.User, home *store.Organization, field string) (html string, proj *store.Project) {
	if home != nil {
		if p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: home.ID, Slug: perfilProject}); err == nil {
			proj = &p
			// En duda no se pinta: el README que hay hoy en ese nombre puede ser de otro proyecto.
			if p.JigdDoubtMs != nil || !s.canView(ctx, p, viewer) {
				return "", proj
			}
			st, err := s.loadStatus(ctx, p)
			if err != nil || st.Tip == 0 {
				return "", proj
			}
			base := "/" + home.Slug + "/" + p.Slug
			return s.readme(db.Sola(ctx), p, st.Tip, "README.md", "", vbase.CodeLinks{Base: base, Tx: st.Tip, AtTip: true}), proj
		}
	}
	if strings.TrimSpace(field) == "" {
		return "", nil
	}
	out, err := md.RenderReadme([]byte(field), md.HTMLOptions{Ctx: ctx})
	if err != nil && !errors.Is(err, md.ErrBusy) {
		return "", nil
	}
	return md.CopyButtons(out), nil
}

// pinCards son los proyectos fijados que siguen siendo públicos y que quien mira puede ver, con el orden elegido: ser público
// no basta si la organización es privada.
func (s *Server) pinCards(ctx context.Context, viewer *store.User, o community.Owner) []vbase.CardVM {
	ids, err := s.com.Pins(ctx, o)
	if err != nil {
		return nil
	}
	ps, err := s.authz.VisibleAmong(ctx, actorOf(viewer), ids) // solo los fijados, no toda la lista
	if err != nil {
		return nil
	}
	visible := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		visible[i] = p.ID
	}
	return s.cardsInOrder(ctx, slices.DeleteFunc(ids, func(id uuid.UUID) bool { return !slices.Contains(visible, id) }))
}

// accountIntro arma la presentación de una persona o un agente.
func (s *Server) accountIntro(ctx context.Context, viewer *store.User, who store.User) vbase.ProfileIntroVM {
	var home *store.Organization
	if org, ok := s.ownOrg(ctx, who); ok {
		home = &org
	}
	html, proj := s.profileReadme(ctx, viewer, home, who.ProfileReadme)
	return vbase.ProfileIntroVM{HTML: html, FromProject: proj != nil, Pins: s.pinCards(ctx, viewer, community.UserOwner(who.ID))}
}

func (s *Server) orgIntro(ctx context.Context, viewer *store.User, org store.Organization) vbase.ProfileIntroVM {
	var vm vbase.ProfileIntroVM
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			html, proj := s.profileReadme(ctx, viewer, &org, org.ProfileReadme)
			vm.HTML, vm.FromProject = html, proj != nil
			return nil
		},
		func(ctx context.Context) error {
			vm.Pins = s.pinCards(ctx, viewer, community.OrgOwner(org.ID))
			return nil
		})
	return vm
}

// ---------- editor ----------

type presTarget struct {
	owner   community.Owner
	Title   string `json:"-"`
	handle  string
	kind    string
	back    string
	Action  string `json:"-"`
	field   string // README guardado
	home    *store.Organization
	Set     func(ctx context.Context, text string) error `json:"-"`
	handles []string
	orgIDs  []uuid.UUID
}

// presentationTarget resuelve de quién es la presentación y si quien pide puede editarla (nil, false si no).
func (s *Server) personTarget(ctx context.Context, u store.User, handle string) (*presTarget, bool) {
	who, err := s.userByHandle(ctx, handle)
	if err != nil {
		return nil, false
	}
	actor := authz.ActorOf(u)
	if who.Kind == "agent" {
		if !actor.IsHuman() || !s.authz.Can(ctx, actor, authz.AgentManage, authz.AgentRes(who)) {
			return nil, false
		}
	} else if who.ID != u.ID {
		return nil, false
	}
	t := &presTarget{owner: community.UserOwner(who.ID), Title: who.DisplayName, handle: who.Handle, kind: who.Kind, back: "/u/" + who.Handle,
		Action: "/u/" + who.Handle + "/presentacion", field: who.ProfileReadme}
	if org, ok := s.ownOrg(ctx, who); ok {
		t.home = &org
	}
	t.Set = func(ctx context.Context, text string) error {
		return s.q.SetUserProfileReadme(ctx, store.SetUserProfileReadmeParams{ID: who.ID, ProfileReadme: text})
	}
	if who.Kind == "agent" {
		t.handles = []string{strings.ToLower(who.Handle)}
	} else if fam, err := s.com.Family(ctx, who.ID); err == nil {
		t.handles = s.com.JigNames(ctx, fam)
	}
	member := who.ID
	if who.Kind == "agent" {
		switch {
		case who.ResponsibleUserID != nil:
			member = *who.ResponsibleUserID
		case who.ResponsibleOrgID != nil:
			t.orgIDs = append(t.orgIDs, *who.ResponsibleOrgID)
		}
	}
	if ms, err := s.q.ListOrgsForUser(ctx, member); err == nil {
		for _, m := range ms {
			t.orgIDs = append(t.orgIDs, m.ID)
		}
	}
	return t, true
}

func (s *Server) orgTarget(ctx context.Context, u store.User, slug string) (*presTarget, bool) {
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if err != nil || !s.authz.Can(ctx, authz.ActorOf(u), authz.OrgSettings, authz.OrgRes(org.ID)) {
		return nil, false
	}
	t := &presTarget{owner: community.OrgOwner(org.ID), Title: org.Name, handle: org.Slug, kind: "org", back: "/" + org.Slug,
		Action: "/orgs/" + org.Slug + "/presentacion", field: org.ProfileReadme, home: &org, orgIDs: []uuid.UUID{org.ID}}
	t.Set = func(ctx context.Context, text string) error {
		return s.q.SetOrgProfileReadme(ctx, store.SetOrgProfileReadmeParams{ID: org.ID, ProfileReadme: text})
	}
	return t, true
}

// pinOptions son los proyectos públicos que la cuenta puede fijar: los de sus organizaciones y donde tiene lands, más lo que ya
// tenía fijado (para que el editor no lo pierda en silencio).
func (s *Server) pinOptions(ctx context.Context, t *presTarget, current []uuid.UUID) []vbase.PinOption {
	pub, ids := s.visibleProjects(ctx, nil)
	byID := map[uuid.UUID]store.Project{}
	for _, p := range pub {
		byID[p.ID] = p
	}
	orgOf := map[uuid.UUID]bool{}
	for _, id := range t.orgIDs {
		orgOf[id] = true
	}
	want := map[uuid.UUID]bool{}
	for _, p := range pub {
		if orgOf[p.OrgID] {
			want[p.ID] = true
		}
	}
	if t.kind != "org" && len(t.handles) > 0 {
		use, _ := s.com.Projects(ctx, t.handles, ids, 100)
		for _, u := range use {
			want[u.ProjectID] = true
		}
	}
	for _, id := range current {
		if _, ok := byID[id]; ok {
			want[id] = true
		}
	}
	orgs := map[uuid.UUID]string{}
	var out []vbase.PinOption
	for id := range want {
		p := byID[id]
		slug, ok := orgs[p.OrgID]
		if !ok {
			if o, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
				slug = o.Slug
			}
			orgs[p.OrgID] = slug
		}
		out = append(out, vbase.PinOption{ID: id.String(), Title: ui.FullName(slug, p.Slug)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// presentationVM arma los campos del estado, los enlaces, el README y lo fijado.
func (s *Server) presentationVM(r *http.Request, t *presTarget) vcomunidad.ProfileEditVM {
	ctx := r.Context()
	vm := vcomunidad.ProfileEditVM{Title: t.Title, Handle: t.handle, Kind: t.kind, Action: t.Action, Back: t.back, Readme: t.field}
	if t.home != nil {
		vm.HomeSlug = t.home.Slug
		if p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: t.home.ID, Slug: perfilProject}); err == nil {
			vm.Project = "/" + t.home.Slug + "/" + p.Slug
			vm.ProjectRef = t.home.Slug + "/" + p.Slug
		}
	}
	cur, err := s.com.PinsRaw(ctx, t.owner)
	if _, _, rerr := s.readableProjects(ctx, nil); err == nil {
		err = rerr
	}
	vm.Options = s.pinOptions(ctx, t, cur)
	for i, id := range cur {
		if i < len(vm.Slots) {
			vm.Slots[i] = id.String()
		}
	}
	if t.kind != "org" && t.owner.User != nil {
		if xerr := s.accountExtrasForm(ctx, &vm, *t.owner.User); err == nil {
			err = xerr
		}
	}
	if err != nil { // en blanco, guardar borraría lo que hay
		s.logErr(r, err)
		vm.Unread = true
	}
	if t.kind == "org" && t.home != nil {
		vm.Discussions = s.orgDiscussionsChoice(r, *t.home)
		vm.Notice = s.orgNoticeForm(r, *t.home)
		vm.About = s.orgAboutForm(ctx, t.home.ID)
		vm.Image = &vbase.OrgImageVM{Action: "/orgs/" + t.home.Slug + "/imagen", Name: t.home.Name, URL: s.orgImageURL(ctx, *t.home)}
	}
	return vm
}

func (s *Server) profileEditForm(w http.ResponseWriter, r *http.Request, u store.User, t *presTarget) {
	// La persona edita todo en una sola página.
	if t.kind != "org" && t.owner.User != nil && *t.owner.User == u.ID {
		http.Redirect(w, r, "/ajustes/perfil", http.StatusSeeOther)
		return
	}
	vm := s.presentationVM(r, t)
	s.presentationNav(r, u, t, &vm)
	vm.Page = s.pageFor(w, r, u, textos.ComunidadGentePresentacionDe.T(r.Context(), t.Title), "", vbase.Crumb{Label: t.Title, Href: t.back}, vbase.Crumb{Label: textos.ComunidadGentePresentacion.T(r.Context())})
	s.render(w, r, http.StatusOK, vcomunidad.PresentationEditPage(vm))
}

func (s *Server) profileEditSave(w http.ResponseWriter, r *http.Request, u store.User, t *presTarget) {
	if !s.formOrFail(w, r) {
		return
	}
	apply, err := s.presentationParse(r, t)
	if err == nil {
		err = apply(r.Context())
	}
	if err != nil {
		vm := s.presentationVM(r, t)
		keepPresentation(&vm, r)
		s.presentationNav(r, u, t, &vm)
		vm.Page = s.pageFor(w, r, u, textos.ComunidadGentePresentacionDe.T(r.Context(), t.Title), "", vbase.Crumb{Label: t.Title, Href: t.back}, vbase.Crumb{Label: textos.ComunidadGentePresentacion.T(r.Context())})
		vm.FlashKind, vm.Flash = "peligro", notSaved(r.Context(), err)
		s.render(w, r, http.StatusUnprocessableEntity, vcomunidad.PresentationEditPage(vm))
		return
	}
	s.finish(w, r, t.Action, nil, textos.ComunidadGenteIntroGuardada.T(r.Context()))
}

// keepPresentation pone sobre el formulario lo que la persona envió, para que un rechazo no se lo devuelva como estaba guardado.
func keepPresentation(vm *vcomunidad.ProfileEditVM, r *http.Request) {
	f := r.PostForm
	if f.Has("readme") {
		vm.Readme = f.Get("readme")
	}
	for i := range vm.Slots {
		if k := "fijado" + strconv.Itoa(i+1); f.Has(k) {
			vm.Slots[i] = f.Get(k)
		}
	}
	keepOrgAbout(vm.About, f)
	if f.Has("estado") {
		vm.StatusMsg = f.Get("estado")
	}
	if f.Has("disponibilidad") {
		vm.StatusAvail = f.Get("disponibilidad")
	}
	if f.Has("enlace_url") || f.Has("enlace_etiqueta") {
		labels, urls := f["enlace_etiqueta"], f["enlace_url"]
		for i := range vm.Links {
			vm.Links[i] = vbase.LinkSlot{}
			if i < len(labels) {
				vm.Links[i].Label = labels[i]
			}
			if i < len(urls) {
				vm.Links[i].URL = urls[i]
			}
		}
	}
}

// presentationParse valida el formulario sin guardar nada y devuelve cómo guardarlo: o se guarda todo o nada.
func (s *Server) presentationParse(r *http.Request, t *presTarget) (func(context.Context) error, error) {
	ctx := r.Context()
	cur, _ := s.com.PinsRaw(ctx, t.owner)
	ok := map[string]bool{}
	for _, o := range s.pinOptions(ctx, t, cur) {
		ok[o.ID] = true
	}
	var ids []uuid.UUID
	for i := 0; i < community.MaxPins; i++ {
		v := strings.TrimSpace(r.PostFormValue("fijado" + string(rune('1'+i))))
		if v == "" {
			continue
		}
		id, err := uuid.Parse(v)
		if err != nil || !ok[v] {
			return nil, errString(textos.ComunidadGenteProyectoNoFijable.T(ctx))
		}
		ids = append(ids, id)
	}
	// Estado y enlaces se validan antes de guardar nada.
	account := t.kind != "org" && t.owner.User != nil
	var status community.Status
	var links []community.Link
	if account {
		var err error
		if status, links, err = accountExtrasParse(r); err != nil {
			return nil, comErr(err)
		}
	}
	// El README del campo solo cuenta mientras no exista el proyecto `perfil`; si existe, el formulario no lo trae.
	fromProject := false
	if t.home != nil {
		if _, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: t.home.ID, Slug: perfilProject}); err == nil {
			fromProject = true
		}
	}
	var readme string
	if !fromProject {
		var err error
		if readme, err = community.CleanProfileReadme(r.PostFormValue("readme")); err != nil {
			return nil, comErr(err)
		}
	}
	org := t.kind == "org" && t.home != nil
	var about func(context.Context, func(context.Context) error) error
	if org {
		var err error
		if about, err = s.orgAboutParse(r, *t.home); err != nil {
			return nil, err
		}
	}
	rest := func(ctx context.Context) error {
		if !fromProject {
			if err := t.Set(ctx, readme); err != nil {
				return err
			}
		}
		if err := s.com.SetPins(ctx, t.owner, ids); err != nil {
			return comErr(err)
		}
		if !account {
			return nil
		}
		if err := s.com.SetStatus(ctx, *t.owner.User, status); err != nil {
			return err
		}
		return s.com.SetLinks(ctx, *t.owner.User, links)
	}
	return func(ctx context.Context) error {
		if org {
			return about(ctx, rest)
		}
		return s.enTransaccion(ctx, rest)
	}, nil
}

// enTransaccion corre fn en una transacción, o dentro de la que ya lleve ctx: lo que guarde con su contexto entra todo o nada.
func (s *Server) enTransaccion(ctx context.Context, fn func(context.Context) error) error {
	tx, err := db.Begin(ctx, s.pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(in); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Server) presentationPerson(save bool) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		t, ok := s.personTarget(r.Context(), u, r.PathValue("handle"))
		if !ok {
			s.fail(w, r, http.StatusForbidden, textos.ComunidadGentePresentacionPersona.T(r.Context()), textos.ComunidadGentePresentacionPersonaAyuda.T(r.Context()))
			return
		}
		if save {
			s.profileEditSave(w, r, u, t)
			return
		}
		s.profileEditForm(w, r, u, t)
	}
}

func (s *Server) presentationOrg(save bool) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		t, ok := s.orgTarget(r.Context(), u, r.PathValue("org"))
		if !ok {
			// Quien no ve la organización recibe el 404 de una inventada; quien la ve pero no la dirige, el 403.
			if _, _, err := s.com.OrgTarget(r.Context(), authz.ActorOf(u), r.PathValue("org"), community.TieNone); err != nil {
				s.targetFail(w, r, err)
				return
			}
			s.fail(w, r, http.StatusForbidden, textos.ComunidadGentePresentacionOrg.T(r.Context()), textos.ComunidadGentePresentacionOrgAyuda.T(r.Context()))
			return
		}
		if save {
			s.profileEditSave(w, r, u, t)
			return
		}
		s.profileEditForm(w, r, u, t)
	}
}

// presentationNav pone en la presentación de una organización las secciones de sus ajustes.
func (s *Server) presentationNav(r *http.Request, u store.User, t *presTarget, vm *vcomunidad.ProfileEditVM) {
	if t.kind != "org" || t.home == nil {
		return
	}
	ctx, c := r.Context(), accounts.Caller{Actor: authz.ActorOf(u)}
	role, _ := s.authz.OrgRole(ctx, c.Actor, t.home.ID)
	duties, _ := s.q.ListMemberDuties(ctx, store.ListMemberDutiesParams{OrgID: t.home.ID, UserID: u.ID})
	nav := s.orgFlags(ctx, c, *t.home, role, "presentacion", duties)
	vm.OrgNav = &nav
}
