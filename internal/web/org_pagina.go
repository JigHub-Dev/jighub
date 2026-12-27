package web

// Qué hace una organización, en su página: descripción, sitio y enlaces (community/org_pagina.go). Se editan en
// /orgs/{org}/presentacion y solo por sus dueños: quién entra ahí lo decide orgTarget.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// orgAboutForm arma los campos con la organización recién leída: el `org` de la petición puede ser el de antes de guardar.
func (s *Server) orgAboutForm(ctx context.Context, orgID uuid.UUID) *vbase.OrgAboutVM {
	org, err := s.q.GetOrg(ctx, orgID)
	if err != nil {
		return nil
	}
	links, err := s.com.OrgLinks(ctx, orgID)
	if err != nil {
		return nil // sin poder leerlos no se ofrece el formulario: guardarlo vacío los borraría
	}
	members, err := s.com.MemberReadme(ctx, orgID)
	if err != nil {
		return nil // lo mismo que con los enlaces
	}
	contact, err := s.com.OrgContact(ctx, orgID)
	if err != nil {
		return nil // lo mismo
	}
	vm := &vbase.OrgAboutVM{Name: org.Name, Description: org.Description, Website: org.Website, ForMembers: members, Location: contact.Location, Email: contact.Email}
	for i, l := range links {
		if i < len(vm.Links) {
			vm.Links[i] = vbase.LinkSlot{Label: l.Label, URL: l.URL}
		}
	}
	return vm
}

// keepOrgAbout pone sobre el formulario lo enviado, para que un rechazo no devuelva lo guardado.
func keepOrgAbout(vm *vbase.OrgAboutVM, f url.Values) {
	if vm == nil || !f.Has("descripcion") {
		return
	}
	vm.Description, vm.Website = f.Get("descripcion"), f.Get("sitio")
	if f.Has("nombre") {
		vm.Name = f.Get("nombre")
	}
	if f.Has("readme_miembros") {
		vm.ForMembers = f.Get("readme_miembros")
	}
	if f.Has("lugar") {
		vm.Location = f.Get("lugar")
	}
	if f.Has("correo_contacto") {
		vm.Email = f.Get("correo_contacto")
	}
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

// orgAboutParse valida sin guardar y devuelve cómo guardarlo, junto con lo que guarde rest: entra todo o nada. Un formulario
// sin `descripcion` solo corre rest.
func (s *Server) orgAboutParse(r *http.Request, org store.Organization) (func(context.Context, func(context.Context) error) error, error) {
	if !r.PostForm.Has("descripcion") {
		return s.enTransaccion, nil
	}
	f := r.PostForm
	about, err := community.CleanOrgAbout(f.Get("descripcion"), f.Get("sitio"), f["enlace_etiqueta"], f["enlace_url"])
	if err != nil {
		return nil, comErr(err)
	}
	// Un envío sin el campo no toca el texto para miembros.
	members, send := "", f.Has("readme_miembros")
	if send {
		if members, err = community.CleanProfileReadme(f.Get("readme_miembros")); err != nil {
			return nil, comErr(err)
		}
	}
	// Igual con el lugar y el correo de contacto.
	contact, sendContact := community.OrgContact{}, f.Has("lugar") || f.Has("correo_contacto")
	if sendContact {
		if contact, err = community.CleanOrgContact(f.Get("lugar"), f.Get("correo_contacto")); err != nil {
			return nil, comErr(err)
		}
	}
	u, logged := s.currentUser(r)
	// El nombre visible (accounts/org_nombre.go); un envío sin el campo no lo toca.
	name := org.Name
	if logged && f.Has("nombre") {
		if name, err = s.accounts.CleanOrgName(r.Context(), accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, org, f.Get("nombre")); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, rest func(context.Context) error) error {
		had, err := s.com.OrgLinks(ctx, org.ID)
		if err != nil {
			return err
		}
		before, err := s.com.MemberReadme(ctx, org.ID)
		if err != nil {
			return err
		}
		if !send {
			members = before
		}
		hadContact, err := s.com.OrgContact(ctx, org.ID)
		if err != nil {
			return err
		}
		if !sendContact {
			contact = hadContact
		}
		var page community.OrgPageWrite
		if !(about.Description == org.Description && about.Website == org.Website && slices.Equal(had, about.Links) && before == members && hadContact == contact) {
			page.About = &about
			if hadContact != contact {
				page.Contact = &contact
			}
			if before != members {
				page.MemberReadme = &members
			}
		}
		// El nombre y lo demás entran juntos o no entra nada.
		if name != org.Name {
			err = s.accounts.SetOrgNameWith(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, org, name, func(ctx context.Context, tx pgx.Tx) error {
				if err := community.WriteOrgPage(ctx, tx, org.ID, page); err != nil {
					return err
				}
				return rest(ctx)
			})
		} else {
			err = s.enTransaccion(ctx, func(ctx context.Context) error {
				if page.About != nil {
					if err := s.com.SetOrgPage(ctx, org.ID, page); err != nil {
						return err
					}
				}
				return rest(ctx)
			})
		}
		if err != nil || page.About == nil {
			return err
		}
		if logged {
			s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug,
				IP: clientIP(r)}.By(authz.ActorOf(u)))
		}
		return nil
	}, nil
}

// orgSearchFrom es a partir de cuántos proyectos se ofrece buscar: con menos se ven todos de un vistazo.
const orgSearchFrom = 7

// searchOrgCards filtra y ordena las tarjetas que quien mira ya ve: no añade ninguna.
func searchOrgCards(ctx context.Context, cards []vbase.CardVM, q url.Values) ([]vbase.CardVM, vbase.OrgSearchVM) {
	vm := vbase.OrgSearchVM{Query: strings.TrimSpace(q.Get("buscar")), Order: q.Get("orden")}
	if !slices.ContainsFunc(vbase.OrgOrderOptions(ctx), func(o vbase.AuditOption) bool { return o.Value == vm.Order }) {
		vm.Order = ""
	}
	vm.On = len(cards) >= orgSearchFrom || vm.Query != "" || vm.Order != ""
	name := func(c vbase.CardVM) string { return strings.ToLower(c.Href[strings.LastIndex(c.Href, "/")+1:]) }
	out := cards
	if want := strings.ToLower(vm.Query); want != "" {
		out = []vbase.CardVM{}
		for _, c := range cards {
			// Sin la organización del título: buscar su nombre los devolvería todos.
			if strings.Contains(name(c)+"\n"+strings.ToLower(c.Description)+"\n"+strings.ToLower(strings.Join(c.Topics, " ")), want) {
				out = append(out, c)
			}
		}
	}
	if vm.Order != "" {
		out = slices.Clone(out)
		sort.SliceStable(out, func(i, j int) bool {
			switch vm.Order {
			case "estrellas":
				return out[i].Stars > out[j].Stars
			case "actividad":
				return out[i].Lands > out[j].Lands
			}
			return name(out[i]) < name(out[j])
		})
	}
	return out, vm
}

// orgReleasesMax es cuántas versiones enseña la página.
const orgReleasesMax = 5

// orgReleases son las últimas versiones de las tarjetas que quien mira ya ve.
func (s *Server) orgReleases(ctx context.Context, cards []community.Card) []vbase.OrgReleaseVM {
	ids := make([]uuid.UUID, len(cards))
	byID := make(map[uuid.UUID]community.Card, len(cards))
	for i, c := range cards {
		ids[i], byID[c.Project.ID] = c.Project.ID, c
	}
	rows, err := s.com.OrgReleases(ctx, ids, orgReleasesMax)
	if err != nil {
		return nil // la sección sobra antes que la página
	}
	var out []vbase.OrgReleaseVM
	for _, v := range rows {
		c := byID[v.ProjectID]
		out = append(out, vbase.OrgReleaseVM{Project: c.Project.Slug, Href: c.Base() + "/versiones/" + v.Tag, Tag: v.Tag, Title: v.Title, At: v.At})
	}
	return out
}

// orgMemberIntro es el texto para miembros ya renderizado; vacío para quien no lo es.
func (s *Server) orgMemberIntro(ctx context.Context, viewer *store.User, org store.Organization) string {
	if viewer == nil || !s.authz.Can(ctx, authz.ActorOf(*viewer), authz.OrgRead, authz.OrgRes(org.ID)) {
		return ""
	}
	text, err := s.com.MemberReadme(ctx, org.ID)
	if err != nil {
		return ""
	}
	html, _ := s.profileReadme(ctx, viewer, nil, text)
	return html
}

// orgListing es nil para quien no es miembro.
func (s *Server) orgListing(ctx context.Context, viewer *store.User, org store.Organization) *vbase.OrgListingVM {
	if viewer == nil {
		return nil
	}
	member, listed, err := s.com.Listing(ctx, org.ID, viewer.ID)
	if err != nil || !member {
		return nil
	}
	return &vbase.OrgListingVM{Action: "/orgs/" + org.Slug + "/mostrarme", Listed: listed, ProfileHidden: viewer.ProfileHidden}
}

// orgListingSave pone o quita a quien lo pide de la página de su organización.
func (s *Server) orgListingSave(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if !s.formOrFail(w, r) {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	listed := formVal(r, "mostrar") == "si"
	found, err := s.com.SetListing(r.Context(), org.ID, u.ID, listed)
	if err == nil && !found { // no es miembro: como si no existiera
		s.notFound(w, r)
		return
	}
	msg := textos.OrgEYaNoSales.T(r.Context(), org.Name)
	if listed {
		msg = textos.OrgESales.T(r.Context(), org.Name)
	}
	if err == nil {
		s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.OrgMemberListing, ResourceKind: "org", ResourceID: org.Slug,
			IP: clientIP(r), Detail: map[string]any{"sale": listed}}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, "/"+org.Slug, err, msg)
}

// orgReleasesAtom es GET /orgs/{org}/versiones.atom: las versiones publicadas de sus proyectos, sin cuenta. Siempre es la
// vista de quien no ha entrado, para que un lector de feeds no reciba nada que no sea público.
func (s *Server) orgReleasesAtom(w http.ResponseWriter, r *http.Request) {
	org, byID, ids, ok := s.orgFeedTarget(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := s.com.OrgReleases(ctx, ids, atomEntries)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgESinVersiones.T(ctx), err.Error())
		return
	}
	page := s.abs("/" + org.Slug)
	self := s.abs("/orgs/" + org.Slug + "/versiones.atom")
	feed := atomFeed{Lang: string(idioma.Actual(ctx)), ID: self, Title: textos.OrgEVersionesDe.T(ctx, org.Name), Subtitle: textos.OrgECadaVersion.T(ctx),
		Links: []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: page}}}
	newest := org.CreatedAt.Time
	if len(rows) > 0 {
		newest = rows[0].At
	}
	for _, v := range rows {
		title := org.Slug + "/" + byID[v.ProjectID].Slug + " " + v.Tag
		href := page + "/" + byID[v.ProjectID].Slug + "/versiones/" + v.Tag
		feed.Entries = append(feed.Entries, atomEntry{ID: href, Title: title, Updated: atomTime(v.At), Published: atomTime(v.At),
			Author: atomName{Name: org.Name}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: href}, Summary: v.Title,
			Content: atomText{Type: "text", Body: v.Title}})
	}
	writeAtom(w, r, feed, newest, false)
}

// orgTopicsMax es cuántos temas enseña la página.
const orgTopicsMax = 8

// orgTopics son los temas más repetidos en las tarjetas que quien mira ve; a igualdad, por orden alfabético.
func orgTopics(cards []vbase.CardVM) []string {
	n := map[string]int{}
	for _, c := range cards {
		for _, t := range c.Topics {
			n[t]++
		}
	}
	out := make([]string, 0, len(n))
	for t := range n {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if n[out[i]] != n[out[j]] {
			return n[out[i]] > n[out[j]]
		}
		return out[i] < out[j]
	})
	return out[:min(len(out), orgTopicsMax)]
}
