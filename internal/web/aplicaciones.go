package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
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
	rlsMaint["aplicaciones"] = "directorio de aplicaciones: la ficha y la instalación miran las organizaciones y proyectos de la persona" // idioma: no
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /aplicaciones", s.appsDirectory)
		g.HandleFunc("GET /aplicaciones/{client}", s.appCardView)
		g.HandleFunc("GET /aplicaciones/{client}/capturas/{shot}", s.appShot)
		g.HandleFunc("GET /aplicaciones/{client}/instalar", s.acct(s.appInstallView))
		g.HandleFunc("POST /aplicaciones/{client}/instalar", s.acct(s.appInstall))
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
		g.HandleFunc("POST /orgs/{org}/aplicaciones/instaladas/{id}/quitar", s.acct(s.orgAppUninstall))

		g.HandleFunc("GET /admin/aplicaciones", s.adminOnly(s.adminAppsView))
		g.HandleFunc("POST /admin/aplicaciones/retirar", s.adminOnly(s.adminAppWithdraw))
		g.HandleFunc("POST /admin/aplicaciones/{id}/aprobar", s.adminOnly(s.adminAppApprove))
		g.HandleFunc("POST /admin/aplicaciones/{id}/rechazar", s.adminOnly(s.adminAppReject))
		g.HandleFunc("POST /admin/aplicaciones/{id}/restaurar", s.adminOnly(s.adminAppRestore))
	})
	for k, v := range map[string]idioma.Texto{
		audit.AppListingSubmitted: textos.CuentasOauthAuditPidioPublicar,
		audit.AppListingApproved:  textos.CuentasOauthAuditAproboFicha,
		audit.AppListingRejected:  textos.CuentasOauthAuditRechazoFicha,
		audit.AppListingHidden:    textos.CuentasOauthAuditSacoDelDirectorio,
		audit.AppWithdrawn:        textos.CuentasOauthAuditRetiroDeInstalacion,
		audit.AppRestored:         textos.CuentasOauthAuditLevantoRetirada,
		audit.AppInstalled:        textos.CuentasOauthAuditInstalo,
		audit.AppUninstalled:      textos.CuentasOauthAuditQuito,
	} {
		vbase.AuditText(k, v)
	}
}

// ---- piezas comunes ----

func scopeWhys(scopes []string, reasons map[string]string) []vcuentas.ScopeWhy {
	var out []vcuentas.ScopeWhy
	for _, i := range oauthsrv.Describe(scopes) {
		out = append(out, vcuentas.ScopeWhy{ScopeInfo: i, Why: reasons[i.Scope]})
	}
	return out
}

func appOf(c oauthsrv.Card) store.OauthApp {
	return store.OauthApp{ID: c.AppID, ClientID: c.ClientID, Name: c.Name, OwnerUserID: c.OwnerUserID, OwnerOrgID: c.OwnerOrgID}
}

func (s *Server) appLine(r *http.Request, c oauthsrv.Card) vcuentas.AppLine {
	a := appOf(c)
	return vcuentas.AppLine{ClientID: c.ClientID, Name: c.Name, Summary: c.Summary, Category: oauthsrv.CategoryText(r.Context(), c.Category), Owner: s.appOwnerLine(r, a),
		HasLogo: c.HasLogo, Third: !s.installationApp(r.Context(), a)}
}

// publicPage arma el Page de una pantalla que también ve quien no ha entrado.
func (s *Server) publicPage(w http.ResponseWriter, r *http.Request, title string, crumbs ...vbase.Crumb) (vbase.Page, *store.User) {
	u, ok := s.currentUser(r)
	p := userPtr(u, ok)
	pg := s.liteUser(w, r, p, "aplicaciones", title, crumbs...)
	pg.Visitante = !ok
	return pg, p
}

// ---- directorio y ficha ----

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
	q, category := vadmin.ClipStr(strings.TrimSpace(r.URL.Query().Get("q")), 80), r.URL.Query().Get("categoria")
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	page = max(1, min(page, 300))
	cards, more, err := s.oauth.Search(r.Context(), q, category, (page-1)*oauthsrv.DirectoryPage)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyoElDirectorio.T(r.Context()), err.Error())
		return
	}
	pg, _ := s.publicPage(w, r, textos.CuentasOauthAplicaciones.T(r.Context()), vbase.Crumb{Label: textos.CuentasOauthAplicaciones.T(r.Context())})
	vm := vcuentas.DirectoryVM{Page: pg, Query: q, Category: category, Categories: oauthsrv.Categories}
	for _, c := range cards {
		vm.Rows = append(vm.Rows, s.appLine(r, c))
	}
	if page > 1 {
		vm.Prev = directoryURL(q, category, page-1)
	}
	if more {
		vm.Next = directoryURL(q, category, page+1)
	}
	s.render(w, r, http.StatusOK, vcuentas.AppsDirectoryPage(vm))
}

func (s *Server) appCardView(w http.ResponseWriter, r *http.Request) {
	card, err := s.oauth.Card(r.Context(), r.PathValue("client"))
	if err != nil {
		if accounts.KindOf(err) == accounts.KindNotFound {
			s.notFound(w, r)
			return
		}
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyoUnaApp.T(r.Context()), err.Error())
		return
	}
	pg, u := s.publicPage(w, r, card.Name, vbase.Crumb{Label: textos.CuentasOauthAplicaciones.T(r.Context()), Href: directoryPath}, vbase.Crumb{Label: card.Name})
	vm := vcuentas.AppCardVM{Page: pg, Card: card, Line: s.appLine(r, card), Scopes: scopeWhys(card.Scopes, card.Reasons)}
	if u != nil && u.Kind != "agent" {
		choices, err := s.oauth.OrgChoices(r.Context(), authz.ActorOf(*u), appOf(card))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronOrgs.T(r.Context()), err.Error())
			return
		}
		for _, o := range choices {
			if o.Blocked {
				vm.Blocked = append(vm.Blocked, o)
			}
		}
		if len(vm.Blocked) > 0 {
			if vm.Requested, err = s.oauth.RequestedOrgs(r.Context(), u.ID, card.AppID); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronPedidos.T(r.Context()), err.Error())
				return
			}
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.AppCardPage(vm))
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
	s.finish(w, r, directoryPath+"/"+url.PathEscape(client), s.oauth.RequestApproval(r.Context(), c, org, app), textos.CuentasOauthSolicitudEnviada.T(r.Context()))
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

// ownedOrgs son las organizaciones que la persona administra como dueña.
func (s *Server) ownedOrgs(r *http.Request, actor authz.Actor) ([]vcuentas.InstallOrg, error) {
	rows, err := s.q.ListOrgsForUser(r.Context(), actor.ID)
	if err != nil {
		return nil, err
	}
	var out []vcuentas.InstallOrg
	for _, o := range rows {
		if s.authz.Can(r.Context(), actor, authz.OrgSettings, authz.OrgRes(o.ID)) {
			out = append(out, vcuentas.InstallOrg{ID: o.ID, Slug: o.Slug, Name: o.Name})
		}
	}
	return out, nil
}

func (s *Server) installVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, orgSlug string) (vcuentas.InstallVM, bool) {
	card, err := s.oauth.Card(r.Context(), r.PathValue("client"))
	switch {
	case accounts.KindOf(err) == accounts.KindNotFound:
		s.notFound(w, r)
		return vcuentas.InstallVM{}, false
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresR2Aplicacion.T(r.Context()), textos.ErroresR2Recarga.T(r.Context()))
		return vcuentas.InstallVM{}, false
	}
	orgs, err := s.ownedOrgs(r, c.Actor)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronOrgs.T(r.Context()), err.Error())
		return vcuentas.InstallVM{}, false
	}
	ctx := r.Context()
	vm := vcuentas.InstallVM{
		Page: s.pageFor(w, r, u, textos.CuentasOauthInstalarNombre.T(ctx, card.Name), "aplicaciones", vbase.Crumb{Label: textos.CuentasOauthAplicaciones.T(ctx), Href: directoryPath},
			vbase.Crumb{Label: card.Name, Href: directoryPath + "/" + url.PathEscape(card.ClientID)}, vbase.Crumb{Label: textos.CuentasOauthInstalar.T(ctx)}),
		Card: card, Line: s.appLine(r, card), Scopes: scopeWhys(card.Scopes, card.Reasons), Orgs: orgs,
	}
	for i := range orgs {
		if orgs[i].Slug == orgSlug {
			vm.Org = &orgs[i]
		}
	}
	if orgSlug != "" && vm.Org == nil {
		s.notFound(w, r)
		return vcuentas.InstallVM{}, false
	}
	projects, ok := s.projectChoices(w, r, u)
	if !ok {
		return vcuentas.InstallVM{}, false
	}
	for _, p := range projects {
		if vm.Org != nil {
			row, err := s.q.GetProjectByID(r.Context(), p.ID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) && r.Method == http.MethodGet {
				s.logErr(r, err)
				s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerProyectos.T(ctx), textos.ErroresR2Recarga.T(ctx))
				return vcuentas.InstallVM{}, false
			}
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
		s.render(w, r, http.StatusOK, vcuentas.AppInstallPage(vm))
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
		s.render(w, r, http.StatusUnprocessableEntity, vcuentas.AppInstallPage(vm))
		return
	}
	if vm.Org != nil {
		s.finish(w, r, "/orgs/"+vm.Org.Slug+"/aplicaciones", nil, textos.CuentasOauthInstaladaEn.T(r.Context(), vm.Org.Name))
		return
	}
	s.finish(w, r, directoryPath+"/"+url.PathEscape(vm.Card.ClientID), nil, textos.CuentasOauthInstalada.T(r.Context()))
}

// ---- quitar ----

func (s *Server) appUninstall(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/aplicaciones", s.oauth.Uninstall(r.Context(), c, id), textos.CuentasOauthQuitadaConAcceso.T(r.Context()))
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
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.UninstallOrg(r.Context(), c, org.ID, id), textos.CuentasOauthQuitadaDeOrg.T(r.Context()))
}

// ---- la ficha de quien la hizo ----

func (s *Server) listingVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vcuentas.ListingVM, bool) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return vcuentas.ListingVM{}, false
	}
	app, card, err := s.oauth.Listing(r.Context(), c, id)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyoLaFicha.T(r.Context()), err.Error())
		return vcuentas.ListingVM{}, false
	}
	ctx := r.Context()
	base := appBase(org) + "/" + id.String()
	vm := vcuentas.ListingVM{Base: base, App: app, Card: card, Categories: oauthsrv.Categories}
	if org == "" {
		vm.Page = devPage(s, w, r, u, textos.CuentasOauthFichaDe.T(ctx, app.Name), vbase.Crumb{Label: app.Name, Href: base}, vbase.Crumb{Label: textos.CuentasOauthFicha.T(ctx)})
	} else {
		vm.Page = s.pageFor(w, r, u, textos.CuentasOauthFichaDe.T(ctx, app.Name), "orgs", vbase.Crumb{Label: org, Href: "/orgs/" + org}, vbase.Crumb{Label: app.Name, Href: base}, vbase.Crumb{Label: textos.CuentasOauthFicha.T(ctx)})
	}
	for _, i := range oauthsrv.Describe(app.Scopes) {
		vm.Scopes = append(vm.Scopes, vcuentas.ListingScope{Scope: i.Scope, Label: i.Name(ctx), Why: card.Reasons[i.Scope]})
	}
	return vm, true
}

func (s *Server) listingView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, ok := s.listingVM(w, r, u, c); ok {
		s.render(w, r, http.StatusOK, vcuentas.ListingPage(vm))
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
		s.render(w, r, http.StatusUnprocessableEntity, vcuentas.ListingPage(vm))
		return
	}
	msg := textos.CuentasOauthFichaGuardada.T(r.Context())
	if vm.Card.Status == oauthsrv.ListingApproved {
		msg = textos.CuentasOauthFichaEnRevision.T(r.Context())
	}
	s.finish(w, r, vm.Base+"/ficha", nil, msg)
}

func (s *Server) listingSubmit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.SubmitListing(r.Context(), c, id), textos.CuentasOauthFichaEnviada.T(r.Context()))
}

func (s *Server) listingHide(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.UnpublishListing(r.Context(), c, id), textos.CuentasOauthFichaFuera.T(r.Context()))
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
		s.finish(w, r, back, errString(idioma.Mensaje(r.Context(), gallery.ErrTooBig)), "")
		return
	}
	f, _, err := r.FormFile("captura")
	if err != nil {
		s.finish(w, r, back, errString(idioma.Mensaje(r.Context(), gallery.ErrEmpty)), "")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gallery.MaxUploadBytes+1))
	if err != nil {
		s.finish(w, r, back, errString(textos.CuentasOauthImagenNoLeida.T(r.Context())), "")
		return
	}
	s.finish(w, r, back, s.oauth.AddShot(r.Context(), c, id, data, formVal(r, "texto")), textos.CuentasOauthCapturaAnadida.T(r.Context()))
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
	s.finish(w, r, appBase(org)+"/"+id.String()+"/ficha", s.oauth.DeleteShot(r.Context(), c, id, shot), textos.CuentasOauthCapturaBorrada.T(r.Context()))
}

// ---- administración ----

func (s *Server) adminAppsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	queue, err := s.oauth.ReviewQueue(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyoLaCola.T(r.Context()), err.Error())
		return
	}
	gone, err := s.oauth.WithdrawnApps(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronRetiradas.T(r.Context()), err.Error())
		return
	}
	ctx := r.Context()
	vm := vcuentas.AdminAppsVM{Page: s.pageFor(w, r, u, textos.CuentasOauthAplicaciones.T(ctx), "admin", vbase.Crumb{Label: textos.CuentasOauthAdministracion.T(ctx), Href: "/admin"}, vbase.Crumb{Label: textos.CuentasOauthAplicaciones.T(ctx)}), Withdrawn: gone}
	for _, card := range queue {
		vm.Queue = append(vm.Queue, vcuentas.ReviewItem{Card: card, Owner: s.appOwnerLine(r, appOf(card)), Scopes: scopeWhys(card.Scopes, card.Reasons)})
	}
	s.render(w, r, http.StatusOK, vcuentas.AdminAppsPage(vm))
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
		s.finish(w, r, "/admin/aplicaciones", s.oauth.ApproveListing(r.Context(), c, id, rev), textos.CuentasOauthFichaPublicada.T(r.Context()))
	}
}

func (s *Server) adminAppReject(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if id, rev, ok := s.reviewTarget(w, r); ok {
		s.finish(w, r, "/admin/aplicaciones", s.oauth.RejectListing(r.Context(), c, id, rev, formVal(r, "motivo")), textos.CuentasOauthFichaDevuelta.T(r.Context()))
	}
}

func (s *Server) adminAppWithdraw(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/admin/aplicaciones", s.oauth.Withdraw(r.Context(), c, formVal(r, "cliente"), formVal(r, "motivo")), textos.CuentasOauthAppRetirada.T(r.Context()))
}

func (s *Server) adminAppRestore(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/admin/aplicaciones", s.oauth.Restore(r.Context(), c, id), textos.CuentasOauthRetiradaLevantada.T(r.Context()))
}
