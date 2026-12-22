package web

// Autorizar tokens con SSO (docs/diseno/tokens-con-sso.md): Ajustes → SSO y tokens, la misma lista de una sola organización
// (la que alcanza una sesión nacida de su SSO) y la anotación de los rechazos. La regla está en authz/sso_tokens.go.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/sso", s.acct(s.ssoTokensAll))
		g.HandleFunc("GET /orgs/{org}/autorizaciones", s.acct(s.ssoTokensOrg))
		g.HandleFunc("POST /orgs/{org}/autorizaciones", s.acct(s.ssoTokenAuthorize))
		g.HandleFunc("POST /orgs/{org}/autorizaciones/retirar", s.acct(s.ssoTokenWithdraw))
	})
	auditLabels[audit.SSOTokenAuthorized] = "Autorizó un token con SSO"
	auditLabels[audit.SSOTokenWithdrawn] = "Retiró la autorización SSO de un token"
	auditLabels[audit.SSOTokenAnnulled] = "Se anuló la autorización SSO de un token"
	auditLabels[audit.SSOTokenRequired] = "Sus tokens necesitan autorización SSO"
	auditLabels[audit.SSOTokenRejected] = "Token sin autorizar con SSO"
}

// SSOTokensVM es la lista de credenciales por organización.
type SSOTokensVM struct {
	Page
	One  bool // la pantalla de una sola organización
	Orgs []SSOTokenOrg
}

// SSOTokenOrg es una organización que exige SSO, con las credenciales de la persona.
type SSOTokenOrg struct {
	Org    store.Organization
	Active bool // la sesión del navegador es, ahora, una sesión SSO de la organización
	// Narrowed: la sesión nació de su SSO. Solo ve lo ya autorizado aquí y no autoriza nada más.
	Narrowed bool
	Rows     []SSOTokenRow
}

// SSOTokenRow es una credencial: un token, una aplicación o una sesión de terminal o de jig.
type SSOTokenRow struct {
	ID         uuid.UUID
	IsGrant    bool
	Name       string
	Detail     string
	Agent      string // del agente personal que la lleva; vacío si es de la persona
	Authorized time.Time
}

// ssoCredentials son las credenciales vivas que actúan por la persona: las suyas y las de sus agentes.
func (s *Server) ssoCredentials(ctx context.Context, u store.User) ([]SSOTokenRow, error) {
	agents, err := s.q.ListAgentsOfUser(ctx, &u.ID)
	if err != nil {
		return nil, err
	}
	var out []SSOTokenRow
	for _, who := range append([]store.User{u}, agents...) {
		tokens, err := s.q.ListTokensOfUser(ctx, who.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range tokens {
			if t.ExpiresAt.Time.Before(time.Now()) {
				continue
			}
			row := SSOTokenRow{ID: t.ID, Name: t.Name, Detail: "Token " + t.Prefix + "…"}
			if who.ID != u.ID {
				row.Agent = who.Handle
			}
			out = append(out, row)
		}
	}
	grants, err := s.q.ListSSOGrantCredentials(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		row := SSOTokenRow{ID: g.ID, IsGrant: true, Name: g.App, Detail: "Aplicación"}
		if g.Machine != "" {
			row.Detail = "Sesión en " + g.Machine
		}
		if g.Handle != u.Handle {
			row.Agent = g.Handle
		}
		out = append(out, row)
	}
	return out, nil
}

// ssoGated son las organizaciones de la persona donde sus credenciales necesitan autorización.
func (s *Server) ssoGated(ctx context.Context, user uuid.UUID) ([]store.ListSSOGatedOrgsRow, error) {
	return s.q.ListSSOGatedOrgs(ctx, store.ListSSOGatedOrgsParams{UserID: user, AdminOnly: s.auth.EnterpriseAdminOnly})
}

// ssoPending son las mismas, para decir al aprobar una máquina o una aplicación dónde falta autorizarla. Sin poder leerlas,
// ninguna: la regla no depende del aviso.
func (s *Server) ssoPending(ctx context.Context, user uuid.UUID) []store.ListSSOGatedOrgsRow {
	orgs, err := s.ssoGated(ctx, user)
	if err != nil {
		slog.ErrorContext(ctx, "sso: no se pudieron leer las organizaciones donde autorizar", "error", err)
		return nil
	}
	return orgs
}

// ssoTokenOrg es lo que se puede ver y tocar de la organización. Quien manda en su proveedor puede entrar como la persona,
// y no por eso lee cómo se llaman sus demás credenciales: a una sesión nacida del SSO solo le queda lo ya autorizado aquí.
func (s *Server) ssoTokenOrg(ctx context.Context, c accounts.Caller, org store.Organization, creds []SSOTokenRow, given []store.ListSSOTokenAuthorizationsRow) (SSOTokenOrg, error) {
	out := SSOTokenOrg{Org: org, Narrowed: authz.Narrowed(ctx, c.Actor.ID)}
	var err error
	if out.Active, err = s.authz.HasSSOSession(ctx, c.Actor, org.ID); err != nil {
		return out, err
	}
	at := map[uuid.UUID]time.Time{}
	for _, a := range given {
		if a.OrgID == org.ID {
			at[a.CredentialID] = a.CreatedAt.Time
		}
	}
	for _, row := range creds {
		row.Authorized = at[row.ID]
		if out.Narrowed && row.Authorized.IsZero() {
			continue
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// ssoTokensRender pinta las dos pantallas; only es la organización de la segunda.
func (s *Server) ssoTokensRender(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, only *store.Organization) {
	ctx := r.Context()
	vm := SSOTokensVM{One: only != nil}
	err := func() error {
		var orgs []store.Organization
		if only != nil {
			orgs = []store.Organization{*only}
		} else {
			gated, err := s.ssoGated(ctx, u.ID)
			if err != nil {
				return err
			}
			for _, g := range gated {
				org, err := s.q.GetOrg(ctx, g.ID)
				if err != nil {
					return err
				}
				orgs = append(orgs, org)
			}
		}
		creds, err := s.ssoCredentials(ctx, u)
		if err != nil {
			return err
		}
		given, err := s.q.ListSSOTokenAuthorizations(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, org := range orgs {
			row, err := s.ssoTokenOrg(ctx, c, org, creds, given)
			if err != nil {
				return err
			}
			vm.Orgs = append(vm.Orgs, row)
		}
		return nil
	}()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus tokens", err.Error())
		return
	}
	if only != nil {
		vm.Page = s.pageFor(w, r, u, "Tus tokens en "+only.Name, "orgs", Crumb{Label: "Organizaciones", Href: "/orgs"},
			Crumb{Label: only.Name, Href: "/orgs/" + only.Slug}, Crumb{Label: "Tus tokens"})
		// Al entrar con SSO desde aquí se vuelve aquí.
		if len(vm.Orgs) == 1 && !vm.Orgs[0].Active {
			s.rememberReturn(w, r.URL.RequestURI())
		}
	} else {
		vm.Page = s.pageFor(w, r, u, "SSO y tokens", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "SSO y tokens"})
	}
	s.render(w, r, http.StatusOK, ssoTokensPage(vm))
}

func (s *Server) ssoTokensAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.ssoTokensRender(w, r, u, c, nil)
}

// ssoTokenLoad da la organización de la dirección si exige SSO y la persona es miembro; para los demás no existe.
func (s *Server) ssoTokenLoad(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err == nil {
		role, rerr := s.authz.OrgRole(ctx, c.Actor, org.ID)
		gated, gerr := s.ssoGated(ctx, c.Actor.ID)
		if rerr != nil || gerr != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar la organización", "Vuelve a cargar la página.")
			return org, false
		}
		for _, g := range gated {
			if g.ID == org.ID && role != authz.RoleNone {
				return org, true
			}
		}
	}
	s.notFound(w, r)
	return org, false
}

func (s *Server) ssoTokensOrg(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoTokenLoad(w, r, c)
	if !ok {
		return
	}
	s.ssoTokensRender(w, r, u, c, &org)
}

// ssoTokenForm lee la organización, la credencial (de la persona, y que esta sesión pueda ver) y a dónde volver.
func (s *Server) ssoTokenForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (store.Organization, SSOTokenRow, string, bool) {
	var none SSOTokenRow
	if !s.formOrFail(w, r) {
		return store.Organization{}, none, "", false
	}
	org, ok := s.ssoTokenLoad(w, r, c)
	if !ok {
		return org, none, "", false
	}
	back := "/orgs/" + org.Slug + "/autorizaciones"
	if formVal(r, "desde") == "ajustes" {
		back = "/ajustes/sso"
	}
	ctx := r.Context()
	var seen SSOTokenOrg
	creds, err := s.ssoCredentials(ctx, u)
	if err == nil {
		var given []store.ListSSOTokenAuthorizationsRow
		if given, err = s.q.ListSSOTokenAuthorizations(ctx, u.ID); err == nil {
			seen, err = s.ssoTokenOrg(ctx, c, org, creds, given)
		}
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus tokens", err.Error())
		return org, none, "", false
	}
	id := formVal(r, "credencial")
	for _, row := range seen.Rows {
		if row.ID.String() == id {
			return org, row, back, true
		}
	}
	s.notFound(w, r)
	return org, none, "", false
}

func (s *Server) ssoTokenAudit(ctx context.Context, c accounts.Caller, org store.Organization, action string, row SSOTokenRow) {
	kind := "token"
	if row.IsGrant {
		kind = "grant"
	}
	s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: kind, ResourceID: row.ID.String(), IP: c.IP,
		Detail: map[string]any{"nombre": row.Name, "organización": org.Slug}}.By(c.Actor))
}

func (s *Server) ssoTokenAuthorize(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	// Lo que sale del proveedor de una empresa no le abre más credenciales: hace falta además la sesión propia.
	if authz.Narrowed(r.Context(), u.ID) {
		s.finish(w, r, "/orgs/"+escape(r.PathValue("org"))+"/autorizaciones",
			errString("Para autorizar otro, entra a tu cuenta con tu passkey o tu acceso normal y, desde ahí, con el inicio de sesión único de la organización."), "")
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	org, row, back, ok := s.ssoTokenForm(w, r, u, c)
	if !ok {
		return
	}
	ctx := r.Context()
	params := store.AuthorizeSSOTokenParams{OrgID: org.ID, UserID: u.ID, CreatedIp: c.IP, TokenHash: auth.SessionHash(sessionToken(r))}
	if row.IsGrant {
		params.GrantID = &row.ID
	} else {
		params.TokenID = &row.ID
	}
	active, err := s.authz.HasSSOSession(ctx, c.Actor, org.ID)
	if err == nil && active {
		// Una autorización anterior que ya no valga (otra conexión) se sustituye.
		_, err = s.q.WithdrawSSOTokenAuthorization(ctx, store.WithdrawSSOTokenAuthorizationParams{OrgID: org.ID, UserID: u.ID, CredentialID: row.ID})
	}
	var n int64
	if err == nil && active {
		n, err = s.q.AuthorizeSSOToken(ctx, params)
	}
	if err == nil && n == 0 {
		err = errString("Para autorizar, entra antes con el inicio de sesión único de la organización.")
	}
	if err == nil {
		s.ssoTokenAudit(ctx, c, org, audit.SSOTokenAuthorized, row)
	}
	s.finish(w, r, back, err, "Autorizado en "+org.Name+".")
}

// ssoTokenWithdraw no pide sesión SSO: quitar acceso no puede depender de tenerlo.
func (s *Server) ssoTokenWithdraw(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, row, back, ok := s.ssoTokenForm(w, r, u, c)
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := s.q.WithdrawSSOTokenAuthorization(ctx, store.WithdrawSSOTokenAuthorizationParams{OrgID: org.ID, UserID: u.ID, CredentialID: row.ID})
	if err == nil && n > 0 {
		s.ssoTokenAudit(ctx, c, org, audit.SSOTokenWithdrawn, row)
	}
	s.finish(w, r, back, err, "Autorización retirada. Un token ya emitido hacia jig vale como mucho 5 minutos más.")
}

// auditSSOTokenRejections anota lo que la petición se encontró cerrado por un token sin autorizar. Como las redes, al acabar.
func (s *Server) auditSSOTokenRejections(ctx context.Context, ip string) {
	for _, x := range authz.SSORejections(ctx) {
		org, err := s.q.GetOrg(ctx, x.Org)
		if err != nil {
			continue
		}
		s.audit.Log(rls.WithOrg(context.WithoutCancel(ctx), org.ID), audit.Event{OrgID: &org.ID, ActorID: x.Account, ActorKind: x.Kind, TokenID: x.TokenID,
			Action: audit.SSOTokenRejected, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: ip})
	}
}
