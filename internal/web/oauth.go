package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Pantallas del servidor OAuth 2.1 (internal/oauthsrv): el consentimiento de /oauth/authorize, Ajustes → Aplicaciones autorizadas,
// Ajustes → Desarrollador → Aplicaciones OAuth y Organización → Aplicaciones. Los endpoints de protocolo (token, revoke,
// introspect, register, metadatos) los atiende oauthsrv directamente.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /oauth/authorize", s.oauthAuthorize)
		g.HandleFunc("POST /oauth/authorize", s.acct(s.oauthDecide))
		g.HandleFunc("POST /oauth/authorize/solicitar", s.acct(s.oauthRequestApproval))
		g.HandleFunc("POST /oauth/revoke", s.oauth.HandleRevoke)
		g.HandleFunc("POST /oauth/introspect", s.oauth.HandleIntrospect)
		g.HandleFunc("POST /oauth/register", s.oauth.HandleRegister)
		g.HandleFunc("GET /oauth/apps/{client}/logo", s.oauthLogo)
		g.HandleFunc("GET /.well-known/oauth-protected-resource", s.oauth.HandleResourceMetadata)
		g.HandleFunc("GET /.well-known/oauth-protected-resource/{path...}", s.oauth.HandleResourceMetadata)

		g.HandleFunc("GET /ajustes/aplicaciones", s.acct(s.oauthGrantsView))
		g.HandleFunc("POST /ajustes/aplicaciones/{id}/retirar", s.acct(s.oauthGrantRevoke))
		g.HandleFunc("GET /ajustes/desarrollador/aplicaciones", s.acct(s.oauthAppsView))
		g.HandleFunc("POST /ajustes/desarrollador/aplicaciones", s.acct(s.fresh(s.oauthAppCreate)))
		g.HandleFunc("GET /ajustes/desarrollador/aplicaciones/{id}", s.acct(s.oauthAppView))
		g.HandleFunc("POST /ajustes/desarrollador/aplicaciones/{id}", s.acct(s.oauthAppSave))
		g.HandleFunc("POST /ajustes/desarrollador/aplicaciones/{id}/secreto", s.acct(s.fresh(s.oauthAppRotate)))
		g.HandleFunc("POST /ajustes/desarrollador/aplicaciones/{id}/logo", s.acct(s.oauthAppLogo))
		g.HandleFunc("POST /ajustes/desarrollador/aplicaciones/{id}/borrar", s.acct(s.oauthAppDelete))

		g.HandleFunc("GET /orgs/{org}/aplicaciones", s.acct(s.orgAppsView))
		g.HandleFunc("POST /orgs/{org}/aplicaciones", s.acct(s.fresh(s.orgAppCreate)))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/politica", s.acct(s.orgAppsPolicy))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/aprobar", s.acct(s.orgAppsApprove))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/solicitudes/{id}/descartar", s.acct(s.orgAppsDismiss))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/{id}/quitar", s.acct(s.orgAppsUnapprove))
		g.HandleFunc("GET /orgs/{org}/aplicaciones/{id}", s.acct(s.orgAppView))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/{id}", s.acct(s.oauthAppSave))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/{id}/secreto", s.acct(s.fresh(s.oauthAppRotate)))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/{id}/logo", s.acct(s.oauthAppLogo))
		g.HandleFunc("POST /orgs/{org}/aplicaciones/{id}/borrar", s.acct(s.oauthAppDelete))
	})
	for k, v := range map[string]idioma.Texto{
		audit.OAuthAppCreated:          textos.CuentasOauthAuditCreada,
		audit.OAuthAppUpdated:          textos.CuentasOauthAuditCambiada,
		audit.OAuthAppDeleted:          textos.CuentasOauthAuditBorrada,
		audit.OAuthAppSecretRotated:    textos.CuentasOauthAuditSecretoRotado,
		audit.OAuthAppRegistered:       textos.CuentasOauthAuditClienteDinamico,
		audit.OAuthRegistrationChanged: textos.CuentasOauthAuditRegistro,
		audit.OAuthGrantCreated:        textos.CuentasOauthAuditAutorizo,
		audit.OAuthGrantDenied:         textos.CuentasOauthAuditRechazo,
		audit.OAuthGrantRevoked:        textos.CuentasOauthAuditRetiroAcceso,
		audit.OAuthGrantBlocked:        textos.CuentasOauthAuditNoAprobada,
		audit.OAuthTokenRevoked:        textos.CuentasOauthAuditTokenRevocado,
		audit.OAuthTokenReuse:          textos.CuentasOauthAuditTokenReusado,
		audit.OAuthTokenRejected:       textos.CuentasOauthAuditClienteRechazado,
		audit.OAuthOrgPolicy:           textos.CuentasOauthAuditPolitica,
		audit.OAuthOrgAppApproved:      textos.CuentasOauthAuditAproboTercero,
		audit.OAuthOrgAppRemoved:       textos.CuentasOauthAuditQuitoAprobada,
		audit.OAuthOrgAppRequested:     textos.CuentasOauthAuditPidioAprobar,
		audit.OAuthOrgRequestDismissed: textos.CuentasOauthAuditDescarto,
	} {
		vbase.AuditText(k, v)
	}
}

// ---- consentimiento ----

// oauthAuthRequest lee los parámetros de la petición de autorización, venga por la dirección o por el formulario.
func oauthAuthRequest(v url.Values) oauthsrv.AuthRequest {
	return oauthsrv.AuthRequest{ResponseType: v.Get("response_type"), ClientID: v.Get("client_id"), RedirectURI: v.Get("redirect_uri"), Scope: v.Get("scope"),
		State: v.Get("state"), CodeChallenge: v.Get("code_challenge"), CodeChallengeMethod: v.Get("code_challenge_method"), Resources: v["resource"]}
}

// oauthFail muestra un error de la petición. Si la aplicación o su dirección de retorno no son de fiar, nunca se redirige. Al
// abrir la dirección (GET) tampoco: cualquiera registra una aplicación con su sitio como retorno y reparte un enlace con un
// error a propósito, así que se enseña a dónde lleva y decide la persona.
func (s *Server) oauthFail(w http.ResponseWriter, r *http.Request, f *oauthsrv.AuthFailure) {
	noStore(w)
	if !f.ToPage {
		if r.Method == http.MethodPost {
			s.leavePage(w, r, s.oauth.FailureURL(f), textos.CuentasOauthVolviendo.T(r.Context()))
			return
		}
		s.render(w, r, http.StatusBadRequest, vbase.OauthFailPage(vbase.OAuthFailVM{AuthPage: vbase.AuthPage{Title: textos.CuentasOauthNoSePuedeAutorizar.T(r.Context()), Origin: s.origin},
			Detail: f.Message(r.Context()), Host: returnHost(f.RedirectURI), To: s.oauth.FailureURL(f)}))
		return
	}
	status := http.StatusBadRequest
	if f.Code == "server_error" {
		status = http.StatusInternalServerError
	}
	s.fail(w, r, status, textos.CuentasOauthNoSePuedeAutorizar.T(r.Context()), f.Message(r.Context())+" "+textos.CuentasOauthVuelveEIntenta.T(r.Context()))
}

func (s *Server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	az, f := s.oauth.ParseAuthRequest(r.Context(), oauthAuthRequest(r.URL.Query()))
	if f != nil {
		s.oauthFail(w, r, f)
		return
	}
	u, ok := s.currentUser(r)
	if !ok {
		s.rememberReturn(w, r.URL.RequestURI())
		s.toLogin(w, r)
		return
	}
	// Autorizar emite tokens: se confirma antes de ver la pantalla, así el envío no se interrumpe.
	if u.Kind != "agent" && !s.confirmedFor(w, r, u, r.URL.RequestURI()) {
		return
	}
	s.consent(w, r, u, az, nil, "")
}

// consent pinta la pantalla de consentimiento. Con sel y msg vuelve a pintarla tras un error sin perder lo marcado.
func (s *Server) consent(w http.ResponseWriter, r *http.Request, u store.User, az *oauthsrv.Authorization, sel *oauthsrv.Selection, msg string) {
	ctx := r.Context()
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, textos.CuentasOauthAgenteNoAutoriza.T(ctx), textos.CuentasOauthEntraConTuCuenta.T(ctx))
		return
	}
	actor := authz.ActorOf(u)
	orgs, err := s.oauth.OrgChoices(ctx, actor, az.App)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronOrgs.T(ctx), err.Error())
		return
	}
	projects, _, err := s.readProjectOpts(r, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerProyectos.T(ctx), err.Error())
		return
	}
	pg := vbase.Page{Title: textos.CuentasOauthAutorizarNombre.T(ctx, az.App.Name), User: &u, Active: "ajustes", Crumbs: []vbase.Crumb{{Label: textos.CuentasOauthAutorizarUna.T(ctx)}}}
	if msg != "" {
		pg.Flash, pg.FlashKind = msg, "peligro"
	} else {
		pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	}
	vm := vcuentas.ConsentVM{Page: pg, App: az.App, Owner: s.appOwnerLine(r, az.App), Scopes: oauthsrv.Describe(az.Scopes), Extras: s.oauth.Extras(*az), Marked: map[string]bool{}, Orgs: orgs, Projects: projects, Handle: u.Handle,
		ReturnTo: returnHost(az.RedirectURI), ResourceName: textos.CuentasOauthLaAPI.T(ctx), Third: !s.installationApp(ctx, az.App),
		Hidden: map[string]string{"response_type": "code", "client_id": az.App.ClientID, "redirect_uri": az.RedirectURI, "scope": strings.Join(az.Scopes, " "), "state": az.State,
			"code_challenge": az.Challenge, "code_challenge_method": "S256", "resource": az.Resource}}
	if n, limited, err := s.oauth.PersonalLimit(ctx, az.App.ID, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyoInstalacion.T(ctx), err.Error())
		return
	} else if limited {
		vm.Limit = n
	}
	if sel != nil {
		for _, x := range sel.Extra {
			vm.Marked[x] = true
		}
	}
	// Sin proyectos propios no viene marcado «Todo»: alcanzaría los de organizaciones que le den después. Lo que solo pide datos
	// de la cuenta no llega a ningún proyecto y queda como estaba.
	if sel == nil && (len(vm.Extras) > 0 || slices.ContainsFunc(az.Scopes, func(x string) bool { return !strings.HasPrefix(x, "user.") })) {
		if visible, err := s.authz.VisibleProjects(ctx, actor); err != nil || !s.hasOwnProject(ctx, actor, visible) {
			vm.Some, vm.First = true, true
		}
	}
	if sel != nil && !sel.All {
		vm.Some = true
		for i := range vm.Projects {
			for _, id := range sel.ProjectIDs {
				if vm.Projects[i].ID == id {
					vm.Projects[i].Checked = true
				}
			}
		}
	}
	for _, o := range orgs {
		if o.Blocked {
			vm.Blocked = append(vm.Blocked, o.Name)
		}
	}
	vm.SSOOrgs = s.ssoPending(ctx, u.ID)
	if len(vm.Blocked) > 0 {
		if vm.Requested, err = s.oauth.RequestedOrgs(ctx, u.ID, az.App.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronPedidos.T(ctx), err.Error())
			return
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.ConsentPage(vm))
}

func (s *Server) oauthDecide(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	noStore(w)
	if !s.formOrFail(w, r) {
		return
	}
	az, f := s.oauth.ParseAuthRequest(r.Context(), oauthAuthRequest(r.PostForm))
	if f != nil {
		s.oauthFail(w, r, f)
		return
	}
	if r.PostFormValue("decision") != "allow" {
		s.sendOut(w, r, s.oauth.Deny(r.Context(), c, *az), textos.CuentasOauthVolviendo.T(r.Context()))
		return
	}
	if !s.confirmedFor(w, r, u, consentURL(r.PostForm)) { // venció mientras leía: confirma y vuelve a la misma petición
		return
	}
	sel := oauthsrv.Selection{All: r.PostFormValue("alcance") != "algunos", Extra: r.PostForm["extra"]}
	if !sel.All {
		for _, v := range r.PostForm["org"] {
			if id, err := uuid.Parse(v); err == nil {
				sel.OrgIDs = append(sel.OrgIDs, id)
			}
		}
		for _, v := range r.PostForm["proyecto"] {
			if id, err := uuid.Parse(v); err == nil {
				sel.ProjectIDs = append(sel.ProjectIDs, id)
			}
		}
	}
	to, err := s.oauth.Approve(r.Context(), c, *az, sel)
	if err != nil {
		s.consent(w, r, u, az, &sel, s.userMsg(r, err))
		return
	}
	s.sendOut(w, r, to, textos.CuentasOauthVolviendo.T(r.Context()))
}

// oauthRequestApproval anota que la persona pide aprobar la aplicación en una organización y vuelve al consentimiento, que
// ya la muestra como pedida.
func (s *Server) oauthRequestApproval(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	noStore(w)
	if !s.formOrFail(w, r) {
		return
	}
	az, f := s.oauth.ParseAuthRequest(r.Context(), oauthAuthRequest(r.PostForm))
	if f != nil {
		s.oauthFail(w, r, f)
		return
	}
	org, err := uuid.Parse(r.PostFormValue("organizacion"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, consentURL(r.PostForm), s.oauth.RequestApproval(r.Context(), c, org, az.App), textos.CuentasOauthSolicitudEnviada.T(r.Context()))
}

// consentURL reconstruye la dirección de la pantalla de consentimiento desde los campos del formulario.
func consentURL(form url.Values) string {
	back := url.Values{}
	for _, k := range []string{"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method", "resource"} {
		if v := form.Get(k); v != "" {
			back.Set(k, v)
		}
	}
	return "/oauth/authorize?" + back.Encode()
}

func (s *Server) orgAppsDismiss(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.DismissRequest(r.Context(), c, org.ID, id), textos.CuentasOauthSolicitudDescartada.T(r.Context()))
}

// userMsg es lo que se le dice a la persona de un error: el mensaje propio si es de ella, y un aviso genérico si es nuestro.
func (s *Server) userMsg(r *http.Request, err error) string {
	if isUserFacing(err) {
		return oauthsrv.Mensaje(r.Context(), err)
	}
	slog.Error("error en una pantalla de OAuth", "ruta", r.URL.Path, "error", err) // idioma: no
	return textos.CuentasOauthFalloNuestro.T(r.Context())
}

// returnHost es a dónde volverá la persona, en una línea corta.
func returnHost(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return redirect
	}
	if u.Scheme == "https" || u.Scheme == "http" {
		return u.Host
	}
	return u.Scheme + ":"
}

// installationApp dice si la aplicación es de la instalación: la registró quien la administra. Las demás llevan marca.
func (s *Server) installationApp(ctx context.Context, a store.OauthApp) bool {
	if a.Dynamic || a.OwnerUserID == nil {
		return false
	}
	o, err := s.q.GetUser(ctx, *a.OwnerUserID)
	return err == nil && o.IsInstanceAdmin
}

// appOwnerLine dice quién hizo la aplicación.
func (s *Server) appOwnerLine(r *http.Request, a store.OauthApp) string {
	ctx := r.Context()
	switch {
	case a.Dynamic: // «sin verificar» ya lo dicen la píldora y el aviso de la pantalla
		return textos.CuentasOauthClienteAutomatico.T(ctx)
	case a.OwnerOrgID != nil:
		if o, err := s.q.GetOrg(ctx, *a.OwnerOrgID); err == nil {
			// Quien no puede saber de una organización privada tampoco la conoce por una aplicación suya.
			if u, ok := s.currentUser(r); ok && s.orgShown(ctx, o, &u) {
				return textos.CuentasOauthDeLaOrg.T(ctx, o.Name)
			}
			return textos.CuentasOauthDeOrgPrivada.T(ctx)
		}
	case a.OwnerUserID != nil:
		if o, err := s.q.GetUser(ctx, *a.OwnerUserID); err == nil {
			return textos.CuentasOauthHechaPor.T(ctx, o.Handle)
		}
	}
	return ""
}

func (s *Server) oauthLogo(w http.ResponseWriter, r *http.Request) {
	data, typ, ok := s.oauth.Logo(r.Context(), r.PathValue("client"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(data)
}

// ---- Ajustes → Aplicaciones autorizadas ----

// installedRows dice en palabras lo que puede cada aplicación; names son los proyectos que la persona ve.
func installedRows(ctx context.Context, list []oauthsrv.Installed, names map[uuid.UUID]string) []vcuentas.InstalledRow {
	out := make([]vcuentas.InstalledRow, 0, len(list))
	for _, x := range list {
		row := vcuentas.InstalledRow{Installed: x, Scopes: oauthsrv.Describe(x.Scopes), Reach: textos.CuentasOauthEnTodosLosProyectos.T(ctx)}
		if x.LastUsed != nil {
			row.LastUsed = *x.LastUsed
		}
		if !x.All {
			var reach []string
			for _, id := range x.Projects {
				if n, ok := names[id]; ok {
					reach = append(reach, n)
				} else {
					reach = append(reach, textos.CuentasOauthProyectoQueNoVes.T(ctx))
				}
			}
			row.Reach = textos.CuentasOauthSolo.T(ctx, vbase.JoinList(reach))
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) oauthGrantsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	rows, err := s.oauth.GrantsOf(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronApps.T(r.Context()), err.Error())
		return
	}
	_, names := s.projectOpts(r, u)
	orgNames := map[uuid.UUID]string{}
	ctx := r.Context()
	vm := vcuentas.OAuthGrantsVM{Page: s.pageFor(w, r, u, textos.CuentasOauthInstaladas.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasOauthInstaladas.T(ctx)})}
	installed, err := s.oauth.MyInstalls(r.Context(), c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronApps.T(ctx), err.Error())
		return
	}
	vm.Installed = installedRows(ctx, installed, names)
	for _, g := range rows {
		row := vcuentas.OAuthGrantRow{ID: g.ID, Name: g.AppName, ClientID: g.AppClientID, HasLogo: g.AppHasLogo, Scopes: oauthsrv.Describe(g.Scopes), Created: g.CreatedAt.Time,
			LastUsed: g.LastUsedAt.Time, Dynamic: g.AppDynamic}
		row.Expired = aparatos.GrantExpired(row.Created, row.LastUsed, g.TokensUntil.Time)
		switch {
		case g.AppDynamic:
			row.Owner = textos.CuentasOauthClienteSinVerificar.T(ctx)
		case g.AppOwnerOrgID != nil:
			row.Third = true
			if o, err := s.q.GetOrg(r.Context(), *g.AppOwnerOrgID); err == nil {
				row.Owner = textos.CuentasOauthDeLaOrg.T(ctx, o.Name)
			}
		case g.AppOwnerUserID != nil:
			row.Third = true
			if o, err := s.q.GetUser(r.Context(), *g.AppOwnerUserID); err == nil {
				row.Owner, row.Third = textos.CuentasOauthHechaPor.T(ctx, o.Handle), !o.IsInstanceAdmin
			}
		}
		var reach []string
		for _, id := range g.OrgIds {
			n, ok := orgNames[id]
			if !ok {
				if o, err := s.q.GetOrg(r.Context(), id); err == nil {
					n = o.Name
				}
				orgNames[id] = n
			}
			if n != "" {
				reach = append(reach, textos.CuentasOauthTodaLaOrg.T(ctx, n))
			}
		}
		for _, id := range g.ProjectIds {
			if n, ok := names[id]; ok {
				reach = append(reach, n)
			} else {
				reach = append(reach, textos.CuentasOauthProyectoAlQueNoVes.T(ctx))
			}
		}
		if len(reach) == 0 {
			row.Reach = textos.CuentasOauthTodoLoTuyo.T(ctx)
		} else {
			row.Reach = textos.CuentasOauthSolo.T(ctx, vbase.JoinList(reach))
		}
		vm.Rows = append(vm.Rows, row)
	}
	slices.SortStableFunc(vm.Rows, func(a, b vcuentas.OAuthGrantRow) int { return expiredLast(a.Expired, b.Expired) })
	s.render(w, r, http.StatusOK, vcuentas.OauthGrantsPage(vm))
}

func (s *Server) oauthGrantRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/aplicaciones", s.oauth.RevokeGrant(r.Context(), c, id), textos.CuentasOauthAccesoRetirado.T(r.Context()))
}

// ---- aplicaciones de quien desarrolla (personales y de una organización) ----

func scopeOpts(ctx context.Context, checked map[string]bool) []vcuentas.OAuthScopeOpt {
	var out []vcuentas.OAuthScopeOpt
	for _, i := range oauthsrv.AllScopes() {
		out = append(out, vcuentas.OAuthScopeOpt{Scope: i.Scope, Label: i.Name(ctx), Risk: i.Risk, Checked: checked[i.Scope]})
	}
	return out
}

func newAppForm() vcuentas.OAuthAppForm {
	return vcuentas.OAuthAppForm{Scopes: map[string]bool{string(authz.ProjectRead): true, string(authz.UserRead): true}}
}

func appFormOf(a store.OauthApp) vcuentas.OAuthAppForm {
	f := vcuentas.OAuthAppForm{Name: a.Name, Description: a.Description, Homepage: a.HomepageUrl, Redirects: strings.Join(a.RedirectUris, "\n"), Confidential: a.Confidential, Scopes: map[string]bool{}}
	for _, sc := range a.Scopes {
		f.Scopes[sc] = true
	}
	return f
}

// parseAppForm lee el formulario de una aplicación.
func parseAppForm(r *http.Request) (oauthsrv.AppInput, vcuentas.OAuthAppForm) {
	in := oauthsrv.AppInput{Name: formVal(r, "nombre"), Description: formVal(r, "descripcion"), HomepageURL: formVal(r, "pagina"), Confidential: formVal(r, "tipo") == "confidencial"}
	form := vcuentas.OAuthAppForm{Name: in.Name, Description: in.Description, Homepage: in.HomepageURL, Redirects: r.PostFormValue("retornos"), Confidential: in.Confidential, Scopes: map[string]bool{}}
	for _, l := range strings.Split(strings.ReplaceAll(form.Redirects, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			in.RedirectURIs = append(in.RedirectURIs, l)
		}
	}
	for _, p := range r.PostForm["permiso"] {
		in.Scopes = append(in.Scopes, p)
		form.Scopes[p] = true
	}
	return in, form
}

// sameSet compara dos listas sin mirar el orden ni las repeticiones.
func sameSet(a, b []string) bool {
	norm := func(l []string) []string {
		l = slices.Clone(l)
		slices.Sort(l)
		return slices.Compact(l)
	}
	return slices.Equal(norm(a), norm(b))
}

func (s *Server) appRows(rows []oauthsrv.AppRow) []vcuentas.OAuthAppRow {
	out := make([]vcuentas.OAuthAppRow, 0, len(rows))
	for _, a := range rows {
		out = append(out, vcuentas.OAuthAppRow{ID: a.App.ID, Name: a.App.Name, ClientID: a.App.ClientID, Confidential: a.App.Confidential, Users: a.Users, HasLogo: len(a.App.Logo) > 0})
	}
	return out
}

const devBase = "/ajustes/desarrollador/aplicaciones"

func devPage(s *Server, w http.ResponseWriter, r *http.Request, u store.User, title string, last ...vbase.Crumb) vbase.Page {
	cs := append([]vbase.Crumb{{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, {Label: textos.CuentasOauthDesarrollador.T(r.Context()), Href: devBase}}, last...)
	return s.pageFor(w, r, u, title, "ajustes", cs...)
}

func (s *Server) oauthAppsVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vcuentas.OAuthAppsVM, error) {
	rows, err := s.oauth.AppsOf(r.Context(), c, oauthsrv.Owner{UserID: u.ID})
	if err != nil {
		return vcuentas.OAuthAppsVM{}, err
	}
	f := newAppForm()
	return vcuentas.OAuthAppsVM{Page: devPage(s, w, r, u, textos.CuentasOauthAppsOAuth.T(r.Context()), vbase.Crumb{Label: textos.CuentasOauthAppsOAuth.T(r.Context())}), Base: devBase, Rows: s.appRows(rows), Form: f, Scopes: scopeOpts(r.Context(), f.Scopes)}, nil
}

func (s *Server) oauthAppsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, err := s.oauthAppsVM(w, r, u, c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronApps.T(r.Context()), err.Error())
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.OauthAppsPage(vm))
}

func (s *Server) oauthAppCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in, form := parseAppForm(r)
	app, raw, err := s.oauth.CreateApp(r.Context(), c, oauthsrv.Owner{UserID: u.ID}, in)
	if err != nil {
		vm, verr := s.oauthAppsVM(w, r, u, c)
		if verr != nil {
			s.finish(w, r, devBase, err, "")
			return
		}
		vm.Form, vm.Scopes, vm.Err = form, scopeOpts(r.Context(), form.Scopes), s.userMsg(r, err)
		s.render(w, r, http.StatusUnprocessableEntity, vcuentas.OauthAppsPage(vm))
		return
	}
	s.afterAppSaved(w, r, u, c, "", app, raw, textos.CuentasOauthAppCreada.T(r.Context()))
}

// afterAppSaved muestra la aplicación recién creada; con secreto, en la misma respuesta (nunca se vuelve a mostrar).
func (s *Server) afterAppSaved(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, orgSlug string, app store.OauthApp, raw, okMsg string) {
	base := devBase
	if orgSlug != "" {
		base = "/orgs/" + orgSlug + "/aplicaciones"
	}
	if raw == "" {
		s.finish(w, r, base+"/"+app.ID.String(), nil, okMsg)
		return
	}
	noStore(w)
	vm, ok := s.oauthAppVM(w, r, u, c, orgSlug, app.ID)
	if !ok {
		return
	}
	vm.Secret, vm.SecretName = raw, app.Name
	vm.FlashKind, vm.Flash = "ok", okMsg
	s.render(w, r, http.StatusOK, vcuentas.OauthAppPage(vm))
}

// oauthAppVM arma la pantalla de una aplicación (personal con orgSlug vacío; de una organización con su slug).
func (s *Server) oauthAppVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, orgSlug string, id uuid.UUID) (vcuentas.OAuthAppVM, bool) {
	app, users, ok := s.ownApp(w, r, u, c, orgSlug, id)
	if !ok {
		return vcuentas.OAuthAppVM{}, false
	}
	ctx := r.Context()
	base, back := devBase, textos.CuentasOauthAppsOAuth.T(ctx)
	pg := devPage(s, w, r, u, app.Name, vbase.Crumb{Label: back, Href: devBase}, vbase.Crumb{Label: app.Name})
	vm := vcuentas.OAuthAppVM{Page: pg, Base: base, App: app, Users: users, Form: appFormOf(app), Scopes: scopeOpts(ctx, appFormOf(app).Scopes), AuthURL: s.cfg.BaseURL + "/oauth/authorize",
		TokenURL: s.cfg.BaseURL + "/oauth/token"}
	if orgSlug != "" {
		base, back = "/orgs/"+orgSlug+"/aplicaciones", textos.CuentasOauthAplicaciones.T(ctx)
		vm.Page = s.pageFor(w, r, u, app.Name, "orgs", vbase.Crumb{Label: textos.ComunOrganizaciones.T(ctx), Href: "/orgs"}, vbase.Crumb{Label: orgSlug, Href: "/orgs/" + orgSlug}, vbase.Crumb{Label: back, Href: base}, vbase.Crumb{Label: app.Name})
		vm.Base, vm.OrgName = base, orgSlug
	}
	vm.Back = back
	vm.Base = base
	return vm, true
}

// appBelongsTo comprueba que la aplicación es del dueño de la dirección: una dirección de organización no abre la de otra ni una personal.
func (s *Server) appBelongsTo(app store.OauthApp, u store.User, orgSlug string, r *http.Request) (bool, error) {
	if orgSlug == "" {
		return app.OwnerUserID != nil && *app.OwnerUserID == u.ID, nil
	}
	o, err := s.q.GetOrgBySlug(r.Context(), orgSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && app.OwnerOrgID != nil && *app.OwnerOrgID == o.ID, err
}

// ownApp lee la aplicación de la dirección. Si no se puede abrir ya respondió: «no existe» solo si no existe o no es suya.
func (s *Server) ownApp(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, orgSlug string, id uuid.UUID) (store.OauthApp, int32, bool) {
	app, users, err := s.oauth.App(r.Context(), c, id)
	mine := false
	if err == nil {
		mine, err = s.appBelongsTo(app, u, orgSlug, r)
	}
	switch {
	case err != nil && accounts.KindOf(err) != accounts.KindNotFound:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresR2Aplicacion.T(r.Context()), textos.ErroresR2Recarga.T(r.Context()))
	case !mine:
		s.notFound(w, r)
	default:
		return app, users, true
	}
	return app, users, false
}

func (s *Server) oauthAppView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if vm, ok := s.oauthAppVM(w, r, u, c, "", id); ok {
		s.render(w, r, http.StatusOK, vcuentas.OauthAppPage(vm))
	}
}

// appCtx resuelve la aplicación y el dueño de la dirección en las rutas de edición, que sirven a las personales y a las de organización.
func (s *Server) appCtx(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (id uuid.UUID, orgSlug string, ok bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return id, "", false
	}
	orgSlug = r.PathValue("org") // vacío en las rutas personales
	if _, _, ok := s.ownApp(w, r, u, c, orgSlug, id); !ok {
		return id, "", false
	}
	return id, orgSlug, true
}

func appBase(orgSlug string) string {
	if orgSlug == "" {
		return devBase
	}
	return "/orgs/" + orgSlug + "/aplicaciones"
}

func (s *Server) oauthAppSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	in, form := parseAppForm(r)
	// A dónde se entregan los códigos decide quién recibe el acceso: cambiarlo se confirma (el nombre o los permisos, no).
	if _, err := s.oauth.UpdateApp(r.Context(), c, id, in); err != nil {
		vm, ok := s.oauthAppVM(w, r, u, c, org, id)
		if !ok {
			return
		}
		vm.Form, vm.Scopes, vm.Err = form, scopeOpts(r.Context(), form.Scopes), s.userMsg(r, err)
		s.render(w, r, http.StatusUnprocessableEntity, vcuentas.OauthAppPage(vm))
		return
	}
	s.finish(w, r, appBase(org)+"/"+id.String(), nil, textos.CuentasOauthAppGuardada.T(r.Context()))
}

func (s *Server) oauthAppRotate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	app, raw, err := s.oauth.RotateSecret(r.Context(), c, id)
	if err != nil {
		s.finish(w, r, appBase(org)+"/"+id.String(), err, "")
		return
	}
	s.afterAppSaved(w, r, u, c, org, app, raw, textos.CuentasOauthSecretoRotado.T(r.Context()))
}

func (s *Server) oauthAppLogo(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	back := appBase(org) + "/" + id.String()
	done, ok := s.receiveImage(w, r, back, 256<<10)
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(256 << 10); err != nil {
		s.finish(w, r, back, errString(textos.CuentasOauthImagenPesada.T(r.Context())), "")
		return
	}
	if r.PostFormValue("quitar") == "si" {
		s.finish(w, r, back, s.oauth.SetLogo(r.Context(), c, id, nil), textos.CuentasOauthLogoQuitado.T(r.Context()))
		return
	}
	f, _, err := r.FormFile("logo")
	if err != nil {
		s.finish(w, r, back, errString(textos.CuentasOauthEligeImagen.T(r.Context())), "")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil {
		s.finish(w, r, back, errString(textos.CuentasOauthImagenNoLeida.T(r.Context())), "")
		return
	}
	s.finish(w, r, back, s.oauth.SetLogo(r.Context(), c, id, data), textos.CuentasOauthLogoGuardado.T(r.Context()))
}

func (s *Server) oauthAppDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, org, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	s.finish(w, r, appBase(org), s.oauth.DeleteApp(r.Context(), c, id), textos.CuentasOauthAppBorrada.T(r.Context()))
}

// ---- Organización → Aplicaciones ----

func (s *Server) loadOrgApps(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, false
	}
	return org, true
}

func (s *Server) orgAppsVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization) (vcuentas.OrgAppsVM, error) {
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "aplicaciones", textos.CuentasOauthAplicaciones.T(r.Context()))
	f := newAppForm()
	vm := vcuentas.OrgAppsVM{OrgVM: base, Base: "/orgs/" + org.Slug + "/aplicaciones", Form: f, Scopes: scopeOpts(r.Context(), f.Scopes)}
	pol, err := s.oauth.OrgPolicyOf(r.Context(), c, org.ID)
	if err != nil {
		return vm, err
	}
	vm.Policy = pol
	rows, err := s.oauth.AppsOf(r.Context(), c, oauthsrv.Owner{OrgID: org.ID})
	if err != nil {
		return vm, err
	}
	vm.Rows = s.appRows(rows)
	installed, err := s.oauth.OrgInstalls(r.Context(), c, org.ID)
	if err != nil {
		return vm, err
	}
	_, names := s.projectOpts(r, u)
	vm.Installed = installedRows(r.Context(), installed, names)
	return vm, nil
}

func (s *Server) orgAppsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok {
		return
	}
	vm, err := s.orgAppsVM(w, r, u, c, org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasOauthNoSeLeyeronLasApps.T(r.Context()), err.Error())
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgAppsPage(vm))
}

func (s *Server) orgAppCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	in, form := parseAppForm(r)
	app, raw, err := s.oauth.CreateApp(r.Context(), c, oauthsrv.Owner{OrgID: org.ID}, in)
	if err != nil {
		vm, verr := s.orgAppsVM(w, r, u, c, org)
		if verr != nil {
			s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", err, "")
			return
		}
		vm.Form, vm.Scopes, vm.Err = form, scopeOpts(r.Context(), form.Scopes), s.userMsg(r, err)
		s.render(w, r, http.StatusUnprocessableEntity, vcuentas.OrgAppsPage(vm))
		return
	}
	s.afterAppSaved(w, r, u, c, org.Slug, app, raw, textos.CuentasOauthAppCreada.T(r.Context()))
}

func (s *Server) orgAppView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if vm, ok := s.oauthAppVM(w, r, u, c, r.PathValue("org"), id); ok {
		s.render(w, r, http.StatusOK, vcuentas.OauthAppPage(vm))
	}
}

func (s *Server) orgAppsPolicy(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := textos.CuentasOauthSinAprobacion.T(r.Context())
	if on {
		msg = textos.CuentasOauthConAprobacion.T(r.Context())
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.SetRequireApproval(r.Context(), c, org.ID, on), msg)
}

func (s *Server) orgAppsApprove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.ApproveForOrg(r.Context(), c, org.ID, formVal(r, "cliente")), textos.CuentasOauthAprobadaParaOrg.T(r.Context()))
}

func (s *Server) orgAppsUnapprove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgApps(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/aplicaciones", s.oauth.RemoveApproval(r.Context(), c, org.ID, id), textos.CuentasOauthQuitadaDeLaLista.T(r.Context()))
}
