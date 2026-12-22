package web

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/gallery"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

// Directorio de aplicaciones: el directorio y las fichas (públicos), instalar y quitar, la ficha de quien la hizo y la revisión
// de la administración. Ver docs/diseno/directorio-aplicaciones.md.

const directoryPath = "/aplicaciones"

// isShotUpload es la subida de una captura de la ficha, que admite una imagen de hasta 4 MB.
func isShotUpload(path string) bool {
	return strings.HasSuffix(path, "/capturas") && (strings.HasPrefix(path, devBase+"/") || strings.HasPrefix(path, "/orgs/") && strings.Contains(path, "/aplicaciones/"))
}

func init() {
	reserved["aplicaciones"] = true
	rlsMaint["aplicaciones"] = "directorio de aplicaciones: la ficha y la instalación miran las organizaciones y proyectos de la persona"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /aplicaciones", s.appsDirectory)
		g.HandleFunc("GET /aplicaciones/{client}", s.appCardView)
		g.HandleFunc("GET /aplicaciones/{client}/capturas/{shot}", s.appShot)
		g.HandleFunc("GET /aplicaciones/{client}/instalar", s.acct(s.appInstallView))
		g.HandleFunc("POST /aplicaciones/{client}/instalar", s.acct(s.fresh(s.appInstall)))
		g.HandleFunc("POST /aplicaciones/{client}/pedir", s.acct(s.appAsk))

		for _, base := range []string{devBase, "/orgs/{org}/aplicaciones"} {
			g.HandleFunc("GET "+base+"/{id}/ficha", s.acct(s.listingView))
			g.HandleFunc("POST "+base+"/{id}/ficha", s.acct(s.listingSave))
			g.HandleFunc("POST "+base+"/{id}/ficha/enviar", s.acct(s.listingSubmit))
			g.HandleFunc("POST "+base+"/{id}/ficha/retirar", s.acct(s.listingHide))
			g.HandleFunc("POST "+base+"/{id}/capturas", s.acct(s.shotAdd))
			g.HandleFunc("POST "+base+"/{id}/capturas/{shot}/borrar", s.acct(s.shotDelete))
		}

		g.HandleFunc("POST /ajustes/aplicaciones/instaladas/{id}/quitar", s.acct(s.appUninstall))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/instaladas/{id}/quitar", s.acct(s.fresh(s.orgAppUninstall)))

		g.HandleFunc("GET /admin/aplicaciones", s.adminOnly(s.adminAppsView))
		g.HandleFunc("POST /admin/aplicaciones/retirar", s.adminOnly(s.fresh(s.adminAppWithdraw)))
		g.HandleFunc("POST /admin/aplicaciones/{id}/aprobar", s.adminOnly(s.fresh(s.adminAppApprove)))
		g.HandleFunc("POST /admin/aplicaciones/{id}/rechazar", s.adminOnly(s.adminAppReject))
		g.HandleFunc("POST /admin/aplicaciones/{id}/restaurar", s.adminOnly(s.fresh(s.adminAppRestore)))
	})
	for k, v := range map[string]string{
		audit.AppListingSubmitted: "Pidió publicar una aplicación en el directorio",
		audit.AppListingApproved:  "Aprobó la ficha de una aplicación",
		audit.AppListingRejected:  "No aprobó la ficha de una aplicación",
		audit.AppListingHidden:    "Sacó una aplicación del directorio",
		audit.AppWithdrawn:        "Retiró una aplicación de la instalación",
		audit.AppRestored:         "Levantó la retirada de una aplicación",
		audit.AppInstalled:        "Instaló una aplicación",
		audit.AppUninstalled:      "Quitó una aplicación",
	} {
		auditLabels[k] = v
	}
}

// ---- piezas comunes ----

// AppLine es una aplicación en una lista del directorio.
type AppLine struct {
	ClientID string
	Name     string
	Summary  string
	Category string
	Owner    string
	HasLogo  bool
	Third    bool
}

// ScopeWhy es un permiso con el motivo que da la aplicación.
type ScopeWhy struct {
	oauthsrv.ScopeInfo
	Why string
}

func scopeWhys(scopes []string, reasons map[string]string) []ScopeWhy {
	var out []ScopeWhy
	for _, i := range oauthsrv.Describe(scopes) {
		out = append(out, ScopeWhy{ScopeInfo: i, Why: reasons[i.Scope]})
	}
	return out
}

// paragraphs parte la explicación en párrafos por las líneas en blanco.
func paragraphs(text string) []string {
	var out []string
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func appOf(c oauthsrv.Card) store.OauthApp {
	return store.OauthApp{ID: c.AppID, ClientID: c.ClientID, Name: c.Name, OwnerUserID: c.OwnerUserID, OwnerOrgID: c.OwnerOrgID}
}

func (s *Server) appLine(r *http.Request, c oauthsrv.Card) AppLine {
	a := appOf(c)
	return AppLine{ClientID: c.ClientID, Name: c.Name, Summary: c.Summary, Category: oauthsrv.CategoryLabel(c.Category), Owner: s.appOwnerLine(r, a),
		HasLogo: c.HasLogo, Third: !s.installationApp(r.Context(), a)}
}

// publicPage arma el Page de una pantalla que también ve quien no ha entrado.
func (s *Server) publicPage(w http.ResponseWriter, r *http.Request, title string, crumbs ...Crumb) (Page, *store.User) {
	u, ok := s.currentUser(r)
	p := userPtr(u, ok)
	pg := s.liteUser(w, r, p, "aplicaciones", title, crumbs...)
	pg.Visitante = !ok
	return pg, p
}

// ---- directorio y ficha ----

// DirectoryVM es /aplicaciones.
type DirectoryVM struct {
	Page
	Query      string
	Category   string
	Categories []oauthsrv.Category
	Rows       []AppLine
	Prev, Next string // direcciones; vacías si no hay
}

func directoryURL(q, category string, page int) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if category != "" {
		v.Set("categoria", category)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return directoryPath
	}
	return directoryPath + "?" + v.Encode()
}

func (s *Server) appsDirectory(w http.ResponseWriter, r *http.Request) {
	q, category := clipStr(strings.TrimSpace(r.URL.Query().Get("q")), 80), r.URL.Query().Get("categoria")
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	page = max(1, min(page, 300))
	cards, more, err := s.oauth.Search(r.Context(), q, category, (page-1)*oauthsrv.DirectoryPage)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el directorio", err.Error())
		return
	}
	pg, _ := s.publicPage(w, r, "Aplicaciones", Crumb{Label: "Aplicaciones"})
	vm := DirectoryVM{Page: pg, Query: q, Category: category, Categories: oauthsrv.Categories}
	for _, c := range cards {
		vm.Rows = append(vm.Rows, s.appLine(r, c))
	}
	if page > 1 {
		vm.Prev = directoryURL(q, category, page-1)
	}
	if more {
		vm.Next = directoryURL(q, category, page+1)
	}
	s.render(w, r, http.StatusOK, appsDirectoryPage(vm))
}

// AppCardVM es la ficha pública.
type AppCardVM struct {
	Page
	Card      oauthsrv.Card
	Line      AppLine
	Scopes    []ScopeWhy
	Blocked   []oauthsrv.OrgChoice // organizaciones de la persona donde hay que pedirla
	Requested map[uuid.UUID]bool
}

func (s *Server) appCardView(w http.ResponseWriter, r *http.Request) {
	card, err := s.oauth.Card(r.Context(), r.PathValue("client"))
	if err != nil {
		if accounts.KindOf(err) == accounts.KindNotFound {
			s.notFound(w, r)
			return
		}
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la aplicación", err.Error())
		return
	}
	pg, u := s.publicPage(w, r, card.Name, Crumb{Label: "Aplicaciones", Href: directoryPath}, Crumb{Label: card.Name})
	vm := AppCardVM{Page: pg, Card: card, Line: s.appLine(r, card), Scopes: scopeWhys(card.Scopes, card.Reasons)}
	if u != nil && u.Kind != "agent" {
		choices, err := s.oauth.OrgChoices(r.Context(), authz.ActorOf(*u), appOf(card))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus organizaciones", err.Error())
			return
		}
		for _, o := range choices {
			if o.Blocked {
				vm.Blocked = append(vm.Blocked, o)
			}
		}
		if len(vm.Blocked) > 0 {
			if vm.Requested, err = s.oauth.RequestedOrgs(r.Context(), u.ID, card.AppID); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus solicitudes", err.Error())
				return
			}
		}
	}
	s.render(w, r, http.StatusOK, appCardPage(vm))
}

func (s *Server) appAsk(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	client := r.PathValue("client")
	card, err := s.oauth.Card(r.Context(), client)
	if err != nil || !s.formOrFail(w, r) {
		if err != nil {
			s.notFound(w, r)
		}
		return
	}
	org, err := uuid.Parse(r.PostFormValue("organizacion"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	app, err := s.q.GetOAuthApp(r.Context(), card.AppID)
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, directoryPath+"/"+url.PathEscape(client), s.oauth.RequestApproval(r.Context(), c, org, app), "Solicitud enviada.")
}

func (s *Server) appShot(w http.ResponseWriter, r *http.Request) {
	shot, err := uuid.Parse(r.PathValue("shot"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	c := accounts.Caller{IP: clientIP(r)}
	if u, ok := s.currentUser(r); ok {
		c.Actor = authz.ActorOf(u)
	}
	data, public, err := s.oauth.ShotData(r.Context(), c, r.PathValue("client"), shot)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if public {
		h.Set("Cache-Control", "public, max-age=300")
	} else {
		h.Set("Cache-Control", "private, no-store")
	}
	_, _ = w.Write(data)
}

// ---- instalar ----

// InstallOrg es una organización en la que la persona puede instalar.
type InstallOrg struct {
	ID         uuid.UUID
	Slug, Name string
}

// InstallVM es la pantalla de instalar.
type InstallVM struct {
	Page
	Card     oauthsrv.Card
	Line     AppLine
	Scopes   []ScopeWhy
	Orgs     []InstallOrg
	Org      *InstallOrg // nil: en la cuenta
	Projects []ProjectOpt
	Some     bool
	Err      string
}

// ownedOrgs son las organizaciones que la persona administra como dueña.
func (s *Server) ownedOrgs(r *http.Request, actor authz.Actor) ([]InstallOrg, error) {
	rows, err := s.q.ListOrgsForUser(r.Context(), actor.ID)
	if err != nil {
		return nil, err
	}
	var out []InstallOrg
	for _, o := range rows {
		if s.authz.Can(r.Context(), actor, authz.OrgSettings, authz.OrgRes(o.ID)) {
			out = append(out, InstallOrg{ID: o.ID, Slug: o.Slug, Name: o.Name})
		}
	}
	return out, nil
}

func (s *Server) installVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, orgSlug string) (InstallVM, bool) {
	card, err := s.oauth.Card(r.Context(), r.PathValue("client"))
	if err != nil {
		s.notFound(w, r)
		return InstallVM{}, false
	}
	orgs, err := s.ownedOrgs(r, c.Actor)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus organizaciones", err.Error())
		return InstallVM{}, false
	}
	vm := InstallVM{
		Page: s.pageFor(w, r, u, "Instalar "+card.Name, "aplicaciones", Crumb{Label: "Aplicaciones", Href: directoryPath},
			Crumb{Label: card.Name, Href: directoryPath + "/" + url.PathEscape(card.ClientID)}, Crumb{Label: "Instalar"}),
		Card: card, Line: s.appLine(r, card), Scopes: scopeWhys(card.Scopes, card.Reasons), Orgs: orgs,
	}
	for i := range orgs {
		if orgs[i].Slug == orgSlug {
			vm.Org = &orgs[i]
		}
	}
	if orgSlug != "" && vm.Org == nil {
		s.notFound(w, r)
		return InstallVM{}, false
	}
	projects, _ := s.projectOpts(r, u)
	for _, p := range projects {
		if vm.Org != nil {
			row, err := s.q.GetProjectByID(r.Context(), p.ID)
			if err != nil || row.OrgID != vm.Org.ID {
				continue
			}
		}
		vm.Projects = append(vm.Projects, p)
	}
	return vm, true
}

func (s *Server) appInstallView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, ok := s.installVM(w, r, u, c, r.URL.Query().Get("org")); ok {
		s.render(w, r, http.StatusOK, appInstallPage(vm))
	}
}

func (s *Server) appInstall(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, ok := s.installVM(w, r, u, c, r.PostFormValue("org"))
	if !ok {
		return
	}
	rev, _ := strconv.Atoi(r.PostFormValue("revision"))
	in := oauthsrv.InstallInput{ClientID: vm.Card.ClientID, Revision: rev, All: r.PostFormValue("alcance") != "algunos"}
	if vm.Org != nil {
		in.Org = vm.Org.ID
	}
	chosen := map[uuid.UUID]bool{}
	if !in.All {
		for _, v := range r.PostForm["proyecto"] {
			if id, err := uuid.Parse(v); err == nil {
				in.Projects = append(in.Projects, id)
				chosen[id] = true
			}
		}
	}
	if err := s.oauth.Install(r.Context(), c, in); err != nil {
		vm.Some, vm.Err = !in.All, s.userMsg(r, err)
		for i := range vm.Projects {
			vm.Projects[i].Checked = chosen[vm.Projects[i].ID]
		}
		s.render(w, r, http.StatusUnprocessableEntity, appInstallPage(vm))
		return
	}
	if vm.Org != nil {
		s.finish(w, r, "/orgs/"+vm.Org.Slug+"/aplicaciones", nil, "Aplicación instalada en "+vm.Org.Name+". Cada persona la autoriza con su cuenta.")
		return
	}
	s.finish(w, r, directoryPath+"/"+url.PathEscape(vm.Card.ClientID), nil, "Instalada. Para conectarla, abre la aplicación y autorízala con tu cuenta.")
}

// ---- quitar ----

func (s *Server) appUninstall(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/aplicaciones", s.oauth.Uninstall(r.Context(), c, id), "Aplicación quitada, con todo el acceso que le habías dado.")
}

func (s *Server) orgAppUninstall(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.UninstallOrg(r.Context(), c, org.ID, id), "Aplicación quitada: ya no toca nada de esta organización.")
}

// ---- la ficha de quien la hizo ----

// ListingScope es un permiso de la aplicación y el motivo escrito.
type ListingScope struct {
	Scope, Label, Why string
}

// ListingVM es la pantalla de la ficha.
type ListingVM struct {
	Page
	Base       string // {lista}/{id}
	App        store.OauthApp
	Card       oauthsrv.Card
	Scopes     []ListingScope
	Categories []oauthsrv.Category
	Err        string
}

func (s *Server) listingVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (ListingVM, bool) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return ListingVM{}, false
	}
	app, card, err := s.oauth.Listing(r.Context(), c, id)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la ficha", err.Error())
		return ListingVM{}, false
	}
	base := appBase(org) + "/" + id.String()
	vm := ListingVM{Base: base, App: app, Card: card, Categories: oauthsrv.Categories}
	if org == "" {
		vm.Page = devPage(s, w, r, u, "Ficha de "+app.Name, Crumb{Label: app.Name, Href: base}, Crumb{Label: "Ficha"})
	} else {
		vm.Page = s.pageFor(w, r, u, "Ficha de "+app.Name, "orgs", Crumb{Label: org, Href: "/orgs/" + org}, Crumb{Label: app.Name, Href: base}, Crumb{Label: "Ficha"})
	}
	for _, i := range oauthsrv.Describe(app.Scopes) {
		vm.Scopes = append(vm.Scopes, ListingScope{Scope: i.Scope, Label: i.Label, Why: card.Reasons[i.Scope]})
	}
	return vm, true
}

func (s *Server) listingView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, ok := s.listingVM(w, r, u, c); ok {
		s.render(w, r, http.StatusOK, listingPage(vm))
	}
}

func (s *Server) listingSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, ok := s.listingVM(w, r, u, c)
	if !ok {
		return
	}
	in := oauthsrv.ListingInput{Summary: formVal(r, "resumen"), Details: formVal(r, "explicacion"), Category: formVal(r, "categoria"),
		HelpURL: formVal(r, "ayuda"), PrivacyURL: formVal(r, "privacidad"), Reasons: map[string]string{}}
	for i := range vm.Scopes {
		why := formVal(r, "motivo-"+vm.Scopes[i].Scope)
		in.Reasons[vm.Scopes[i].Scope], vm.Scopes[i].Why = why, why
	}
	if err := s.oauth.SaveListing(r.Context(), c, vm.App.ID, in); err != nil {
		vm.Card.ListingInput, vm.Err = in, s.userMsg(r, err)
		s.render(w, r, http.StatusUnprocessableEntity, listingPage(vm))
		return
	}
	msg := "Ficha guardada."
	if vm.Card.Status == oauthsrv.ListingApproved {
		msg = "Ficha guardada. Si cambió algo, deja de verse en el directorio hasta que la aprueben otra vez."
	}
	s.finish(w, r, vm.Base+"/ficha", nil, msg)
}

func (s *Server) listingSubmit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.SubmitListing(r.Context(), c, id), "Enviada. Se verá en el directorio cuando la apruebe quien administra la instalación.")
}

func (s *Server) listingHide(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.UnpublishListing(r.Context(), c, id), "La ficha ya no está en el directorio.")
}

func (s *Server) shotAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	back := appBase(org) + "/" + id.String() + "/ficha"
	done, ok := s.receiveImage(w, r, back, gallery.MaxUploadBytes+(64<<10))
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(256 << 10); err != nil {
		s.finish(w, r, back, errString(gallery.ErrTooBig.Error()), "")
		return
	}
	f, _, err := r.FormFile("captura")
	if err != nil {
		s.finish(w, r, back, errString(gallery.ErrEmpty.Error()), "")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gallery.MaxUploadBytes+1))
	if err != nil {
		s.finish(w, r, back, errString("No se pudo leer la imagen."), "")
		return
	}
	s.finish(w, r, back, s.oauth.AddShot(r.Context(), c, id, data, formVal(r, "texto")), "Captura añadida.")
}

func (s *Server) shotDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	shot, err := uuid.Parse(r.PathValue("shot"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.DeleteShot(r.Context(), c, id, shot), "Captura borrada.")
}

// ---- administración ----

// ReviewItem es una ficha que espera visto bueno.
type ReviewItem struct {
	Card   oauthsrv.Card
	Owner  string
	Scopes []ScopeWhy
}

// AdminAppsVM es /admin/aplicaciones.
type AdminAppsVM struct {
	Page
	Queue     []ReviewItem
	Withdrawn []oauthsrv.Withdrawn
}

func (s *Server) adminAppsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	queue, err := s.oauth.ReviewQueue(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	gone, err := s.oauth.WithdrawnApps(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las retiradas", err.Error())
		return
	}
	vm := AdminAppsVM{Page: s.pageFor(w, r, u, "Aplicaciones", "admin", Crumb{Label: "Administración", Href: "/admin"}, Crumb{Label: "Aplicaciones"}), Withdrawn: gone}
	for _, card := range queue {
		vm.Queue = append(vm.Queue, ReviewItem{Card: card, Owner: s.appOwnerLine(r, appOf(card)), Scopes: scopeWhys(card.Scopes, card.Reasons)})
	}
	s.render(w, r, http.StatusOK, adminAppsPage(vm))
}

func (s *Server) reviewTarget(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !s.formOrFail(w, r) {
		if err != nil {
			s.notFound(w, r)
		}
		return id, 0, false
	}
	rev, _ := strconv.Atoi(r.PostFormValue("revision"))
	return id, rev, true
}

func (s *Server) adminAppApprove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if id, rev, ok := s.reviewTarget(w, r); ok {
		s.finish(w, r, "/admin/aplicaciones", s.oauth.ApproveListing(r.Context(), c, id, rev), "Ficha publicada.")
	}
}

func (s *Server) adminAppReject(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if id, rev, ok := s.reviewTarget(w, r); ok {
		s.finish(w, r, "/admin/aplicaciones", s.oauth.RejectListing(r.Context(), c, id, rev, formVal(r, "motivo")), "Ficha devuelta a quien la presentó.")
	}
}

func (s *Server) adminAppWithdraw(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/admin/aplicaciones", s.oauth.Withdraw(r.Context(), c, formVal(r, "cliente"), formVal(r, "motivo")), "Aplicación retirada y sus accesos cortados.")
}

func (s *Server) adminAppRestore(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/admin/aplicaciones", s.oauth.Restore(r.Context(), c, id), "Retirada levantada. Los accesos cortados no vuelven solos.")
}
