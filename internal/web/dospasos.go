package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/twofactor"
)

// Verificación en dos pasos (TOTP y códigos de recuperación) y política «exigir 2FA o passkey» por organización.
// Servicios: internal/twofactor, internal/auth (retos al entrar), internal/accounts (política), internal/authz (puerta única).

// secondFactorCookie lleva el id del reto de segundo factor mientras no hay sesión. No autentica a nadie: solo dice a
// jighub qué reto se está resolviendo.
const secondFactorCookie = "jighub_2fa"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/dos-pasos", s.acct(s.dosPasosView))
		g.HandleFunc("POST /ajustes/dos-pasos/iniciar", s.acct(s.fresh(s.dosPasosBegin)))
		g.HandleFunc("POST /ajustes/dos-pasos/confirmar", s.acct(s.fresh(s.dosPasosConfirm)))
		g.HandleFunc("POST /ajustes/dos-pasos/cancelar", s.acct(s.dosPasosCancel))
		g.HandleFunc("POST /ajustes/dos-pasos/codigos", s.acct(s.fresh(s.dosPasosRegenerate)))
		g.HandleFunc("POST /ajustes/dos-pasos/desactivar", s.acct(s.fresh(s.dosPasosDisable)))
		g.HandleFunc("GET /entrar/verificar", s.secondFactorForm)
		g.HandleFunc("POST /entrar/verificar", s.secondFactorSubmit)
		g.HandleFunc("POST /entrar/verificar/cancelar", s.secondFactorCancel)
		g.HandleFunc("GET /orgs/{org}/seguridad", s.acct(s.orgSecurity))
		g.HandleFunc("POST /orgs/{org}/seguridad", s.acct(s.orgSecuritySave))
	})
	for k, v := range map[string]string{
		audit.TOTPEnabled:              "Activó la verificación en dos pasos",
		audit.TOTPDisabled:             "Desactivó la verificación en dos pasos",
		audit.TOTPFailed:               "Código de segundo factor incorrecto",
		audit.TOTPLocked:               "Segundo paso frenado por intentos fallidos",
		audit.TOTPLockedQuiet:          "Segundo paso frenado de nuevo por intentos fallidos",
		audit.RecoveryCodeUsed:         "Usó un código de recuperación",
		audit.RecoveryCodesRegenerated: "Generó códigos de recuperación nuevos",
		audit.SecondFactorRequired:     "Se pidió el segundo factor",
		audit.SecondFactorPassed:       "Pasó el segundo factor",
		audit.OrgStrongAuthOn:          "Exigió dos pasos o passkey a la organización",
		audit.OrgStrongAuthOff:         "Dejó de exigir dos pasos o passkey",
		audit.OrgMadePrivate:           "Hizo privada la organización",
		audit.OrgMadePublic:            "Hizo pública la organización",
	} {
		auditLabels[k] = v
	}
}

// ---- modelos ----

// DosPasosVM es la pantalla Ajustes → Dos pasos.
type DosPasosVM struct {
	Page
	Status     twofactor.Status
	Enrollment *twofactor.Enrollment // alta en curso
	Account    string                // nombre de la cuenta en la app
	Codes      []string              // códigos de recuperación recién generados: se muestran una sola vez
	CodesTitle string
	Passkeys   int
	PolicyOrgs []string // organizaciones que exigen un factor (impiden desactivarlo sin passkey)
	SoloAlta   bool     // sesión de SSO: activa el TOTP y no lo cambia (web/sso_alcance.go)
}

// SegundoFactorVM es la pantalla de entrada «Verificación en dos pasos».
type SegundoFactorVM struct {
	AuthPage
	Handle  string
	ViaText string
	Error   string
}

// StrongAuthWallVM es la pantalla que se ve en una organización que exige un factor que aún no se tiene.
type StrongAuthWallVM struct {
	Page
	Org        store.Organization
	CanTurnOff bool // es dueño: puede cambiar la política desde Seguridad
	SSO        bool // la sesión nació del SSO y no abre los ajustes de la cuenta
	SSOEnrol   bool // salvo el TOTP: a esta cuenta solo la abre ese SSO
}

// OrgSecurityVM es la pestaña Seguridad de la organización.
type OrgSecurityVM struct {
	OrgVM
	Report accounts.StrongAuthReport
	// Domain es la regla «solo miembros de tus dominios» (dominio_miembros.go).
	Domain accounts.MemberDomainStatus
	// AgentTokens son los tokens de agente que no cumplen; solo se miran con alguna política encendida.
	AgentTokens []tokens.OrgAgentToken
}

func claveAgrupada(secret string) string {
	var b strings.Builder
	for i, r := range secret {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func agentesFuera(n int) string {
	if n == 1 {
		return "1 agente de esas personas también queda fuera."
	}
	return itoaN(n) + " agentes de esas personas también quedan fuera."
}

func pluralDP(n int) string {
	if n == 1 {
		return "código"
	}
	return "códigos"
}

func pluralPersonas(n int) string {
	if n == 1 {
		return "persona está"
	}
	return "personas están"
}

// userFacing deja pasar al mensaje los errores de segundo factor que la persona debe leer.
func tfErr(err error) error {
	var locked *twofactor.LockedError
	var policy *twofactor.PolicyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &locked):
		return &accounts.Error{Kind: accounts.KindRate, Msg: err.Error(), Retry: locked.RetryIn()} // finish: 429 con Retry-After
	case errors.As(err, &policy),
		errors.Is(err, twofactor.ErrInvalidCode), errors.Is(err, twofactor.ErrNotEnabled),
		errors.Is(err, twofactor.ErrAlreadyEnabled), errors.Is(err, twofactor.ErrNoEnrollment):
		return errString(err.Error())
	}
	return err
}

// ---- Ajustes → Dos pasos ----

func (s *Server) dosPasosVM(w http.ResponseWriter, r *http.Request, u store.User) (DosPasosVM, error) {
	ctx := r.Context()
	vm := DosPasosVM{Page: s.pageFor(w, r, u, "Verificación en dos pasos", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Dos pasos"}), Account: u.Handle, SoloAlta: authz.Narrowed(ctx, u.ID)}
	st, err := s.twofactor.Status(ctx, u.ID)
	if err != nil {
		return vm, err
	}
	vm.Status = st
	if st.Pending {
		enr, ok, err := s.twofactor.Pending(ctx, u)
		if err != nil {
			return vm, err
		}
		if ok {
			vm.Enrollment = &enr
		}
	}
	if n, err := s.q.CountPasskeys(ctx, u.ID); err == nil {
		vm.Passkeys = int(n)
	}
	if st.Enabled && vm.Passkeys == 0 {
		orgs, err := s.q.StrongAuthOrgsOf(ctx, u.ID)
		if err != nil {
			return vm, err
		}
		for _, o := range orgs {
			vm.PolicyOrgs = append(vm.PolicyOrgs, o.Name)
		}
	}
	return vm, nil
}

func (s *Server) dosPasosView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, err := s.dosPasosVM(w, r, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu verificación en dos pasos", err.Error())
		return
	}
	noStore(w) // muestra la clave de configuración mientras el alta está en curso
	s.render(w, r, http.StatusOK, dosPasosPage(vm))
}

func (s *Server) dosPasosBegin(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	_, err := s.twofactor.Begin(r.Context(), u)
	s.finish(w, r, "/ajustes/dos-pasos", tfErr(err), "")
}

func (s *Server) dosPasosCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/ajustes/dos-pasos", s.twofactor.Cancel(r.Context(), u.ID), "")
}

// withCodes muestra los códigos de recuperación en la respuesta misma (nunca en una redirección ni en la URL).
func (s *Server) withCodes(w http.ResponseWriter, r *http.Request, u store.User, codes []string, title string) {
	vm, err := s.dosPasosVM(w, r, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu verificación en dos pasos", err.Error())
		return
	}
	vm.Codes, vm.CodesTitle = codes, title
	noStore(w)
	s.render(w, r, http.StatusOK, dosPasosPage(vm))
}

func (s *Server) dosPasosConfirm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) || s.codeRateLimited(w, r) {
		return
	}
	codes, err := s.twofactor.Confirm(r.Context(), u, formVal(r, "codigo"), c.IP)
	if err != nil {
		s.finish(w, r, "/ajustes/dos-pasos", tfErr(err), "")
		return
	}
	// Acaba de usar el factor nuevo en una sesión confirmada: no se le pide al instante siguiente.
	if err := s.auth.RaiseConfirmation(r.Context(), u.ID, sessionToken(r), auth.ProofTOTP); err != nil {
		slog.ErrorContext(r.Context(), "confirmar: no se pudo anotar el factor nuevo", "error", err)
	}
	s.withCodes(w, r, u, codes, "Tus códigos de recuperación")
}

func (s *Server) dosPasosRegenerate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	codes, err := s.twofactor.RegenerateRecoveryCodes(r.Context(), u, c.IP)
	if err != nil {
		s.finish(w, r, "/ajustes/dos-pasos", tfErr(err), "")
		return
	}
	s.withCodes(w, r, u, codes, "Códigos de recuperación nuevos")
}

func (s *Server) dosPasosDisable(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.twofactor.Disable(r.Context(), u, c.IP)
	s.finish(w, r, "/ajustes/dos-pasos", tfErr(err), "Verificación en dos pasos desactivada.")
}

// codeRateLimited frena por IP los formularios que prueban códigos (además del bloqueo por cuenta).
func (s *Server) codeRateLimited(w http.ResponseWriter, r *http.Request) bool {
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiados intentos", overRate(w, r, s.codeLimit, ip, codeTries))
		return true
	}
	return false
}

// ---- Entrada: segundo factor ----

// beginSecondFactorPage deja la cookie del reto y manda a la pantalla de verificación.
func (s *Server) beginSecondFactorPage(w http.ResponseWriter, r *http.Request, pending uuid.UUID) {
	s.auth.SetCookie(w, secondFactorCookie, pending.String(), 5*60*1e9)
	http.Redirect(w, r, "/entrar/verificar", http.StatusSeeOther)
}

func (s *Server) challengeFrom(w http.ResponseWriter, r *http.Request) (auth.Challenge, bool) {
	c, err := r.Cookie(secondFactorCookie)
	if err == nil {
		if id, perr := uuid.Parse(c.Value); perr == nil {
			if ch, cerr := s.auth.SecondFactorChallenge(r.Context(), id); cerr == nil {
				return ch, true
			}
		}
	}
	s.auth.SetCookie(w, secondFactorCookie, "", -1)
	s.avisoSet(w, "aviso", "La verificación venció. Vuelve a entrar.")
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
	return auth.Challenge{}, false
}

func viaText(via string) string {
	switch via {
	case "github":
		return " con GitHub"
	case "google":
		return " con Google"
	case "recuperacion":
		return " con un enlace de recuperación"
	case viaEmail:
		return " con un código de correo"
	}
	return ""
}

func (s *Server) secondFactorForm(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.challengeFrom(w, r)
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, segundoFactorPage(SegundoFactorVM{AuthPage: AuthPage{Title: "Verificación en dos pasos", Origin: s.origin}, Handle: ch.User.Handle, ViaText: viaText(ch.Via)}))
}

func (s *Server) secondFactorSubmit(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.challengeFrom(w, r)
	if !ok {
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	redo := func(code int, msg string) {
		noStore(w)
		s.render(w, r, code, segundoFactorPage(SegundoFactorVM{AuthPage: AuthPage{Title: "Verificación en dos pasos", Origin: s.origin}, Handle: ch.User.Handle, ViaText: viaText(ch.Via), Error: msg}))
	}
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		redo(http.StatusTooManyRequests, overRate(w, r, s.codeLimit, ip, codeTries))
		return
	}
	method, err := s.twofactor.Verify(r.Context(), ch.User, formVal(r, "codigo"), clientIP(r))
	if err != nil {
		code := http.StatusUnauthorized
		var locked *twofactor.LockedError
		if errors.As(err, &locked) {
			code = limitStatus(w, r, locked, http.StatusTooManyRequests)
			obs.CountRateLimited(obs.LimiterBloqueo)
		}
		msg := err.Error()
		if tfErr(err) == err { // un fallo nuestro: no se muestra el detalle
			msg = "No pudimos verificar el código. Inténtalo de nuevo."
		}
		redo(code, capitalize(msg))
		return
	}
	if ch.Via == viaEmail { // recuperar el acceso: el código no abre sesión, solo deja crear la passkey nueva
		if err := s.auth.TakeSecondFactor(r.Context(), ch.ID); err != nil {
			s.avisoSet(w, "aviso", "La verificación venció. Empieza de nuevo.")
			http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
			return
		}
		s.audit.Log(r.Context(), audit.Event{ActorID: ch.User.ID, ActorKind: ch.User.Kind, Action: audit.SecondFactorPassed, ResourceKind: "user", ResourceID: ch.User.Handle, IP: clientIP(r),
			Detail: map[string]any{"método": string(method)}})
		s.auth.SetCookie(w, secondFactorCookie, "", -1)
		s.grantRecovery(w, r, ch.User)
		return
	}
	user, token, err := s.auth.FinishSecondFactor(r.Context(), ch.ID, clientOf(r))
	if err != nil {
		s.auth.SetCookie(w, secondFactorCookie, "", -1)
		s.avisoSet(w, "aviso", "La verificación venció. Vuelve a entrar.")
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.SecondFactorPassed, ResourceKind: "user", ResourceID: user.Handle, IP: clientIP(r),
		Detail: map[string]any{"método": string(method)}})
	via := "auth.login." + ch.Via
	if ch.Via == "recuperacion" {
		via = audit.LoginRecovery // el aviso de seguridad sale de esta acción
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: via, ResourceKind: "user", ResourceID: user.Handle, IP: clientIP(r),
		Detail: map[string]any{"segundo_factor": string(method)}})
	s.auth.SetCookie(w, secondFactorCookie, "", -1)
	s.startSession(w, token)
	http.Redirect(w, r, "/proyectos", http.StatusSeeOther)
}

func (s *Server) secondFactorCancel(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(secondFactorCookie); err == nil {
		if id, perr := uuid.Parse(c.Value); perr == nil {
			s.auth.CancelSecondFactor(r.Context(), id)
		}
	}
	s.auth.SetCookie(w, secondFactorCookie, "", -1)
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---- política de la organización ----

// strongAuthPending son las organizaciones que dejan fuera a la persona por no tener passkey ni dos pasos. Tampoco le llegan
// sus avisos (notify.Reader), así que se le dice al entrar. Solo nombres de organizaciones suyas, nunca de proyectos.
func (s *Server) strongAuthPending(ctx context.Context, u store.User) []string {
	own := rls.Maintenance(ctx, "aviso de dos pasos: las organizaciones de la propia persona")
	orgs, err := s.q.StrongAuthOrgsOf(own, u.ID)
	if err != nil || len(orgs) == 0 {
		return nil
	}
	// El factor es de la cuenta: lo que vale para una de esas organizaciones vale para todas.
	if blocked, err := s.authz.StrongAuthBlocked(own, actorOf(&u), orgs[0].ID); err != nil || !blocked {
		return nil
	}
	names := make([]string, len(orgs))
	for i, o := range orgs {
		names[i] = o.Name
	}
	return names
}

// strongAuthWall corta la petición con la pantalla «Esta organización exige verificación en dos pasos» si la política de
// la organización deja fuera a quien pide. Devuelve true si cortó. Es el único sitio de la web que decide esto; la
// decisión misma vive en authz (StrongAuthBlocked) y también frena la API.
func (s *Server) strongAuthWall(w http.ResponseWriter, r *http.Request, org store.Organization, actor authz.Actor) bool {
	if s.ssoWall(w, r, org, actor) { // política «exigir SSO» de la organización (sso.go)
		return true
	}
	if s.sessionAgeWall(w, r, org, actor) { // duración máxima de la sesión (sesion_y_correo.go)
		return true
	}
	if actor.IsAnonymous() || !org.RequireStrongAuth {
		return false
	}
	blocked, err := s.authz.StrongAuthBlocked(r.Context(), actor, org.ID)
	if err != nil {
		return s.failClosed(w, r, err)
	}
	if !blocked {
		return false
	}
	u, _ := s.currentUser(r)
	vm := StrongAuthWallVM{Page: Page{Title: "Verificación en dos pasos", User: &u, Crumbs: []Crumb{{Label: org.Name}}}, Org: org,
		CanTurnOff: s.authz.Can(r.Context(), actor, authz.OrgSecurity, authz.OrgRes(org.ID))}
	if authz.Narrowed(r.Context(), u.ID) {
		vm.SSO, vm.SSOEnrol = true, s.ssoOnlyWayIn(r.Context(), u.ID, org.ID)
	}
	noStore(w)
	setNotice(w, r, "Esta organización exige verificación en dos pasos. Actívala en otra pestaña y vuelve a enviar.")
	s.render(w, r, http.StatusForbidden, strongAuthWallPage(vm))
	return true
}

func (s *Server) failClosed(w http.ResponseWriter, r *http.Request, err error) bool {
	s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar la política de seguridad", err.Error())
	return true
}

func (s *Server) loadOrgSecurity(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !s.authz.Can(r.Context(), c.Actor, authz.OrgSecurity, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, false
	}
	return org, true
}

func (s *Server) orgSecurity(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return
	}
	rep, err := s.accounts.StrongAuthReport(r.Context(), c, org)
	if err != nil {
		s.finish(w, r, "/orgs", err, "")
		return
	}
	domain, err := s.accounts.MemberDomain(r.Context(), c, org)
	if err != nil {
		s.failClosed(w, r, err)
		return
	}
	var agents []tokens.OrgAgentToken
	if rep.Required || org.RequireSso {
		if agents, err = s.tokens.OrgNonCompliant(r.Context(), c, org); err != nil {
			s.failClosed(w, r, err)
			return
		}
	}
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "seguridad", "Seguridad")
	s.render(w, r, http.StatusOK, orgSecurityPage(OrgSecurityVM{OrgVM: base, Report: rep, Domain: domain, AgentTokens: agents}))
}

func (s *Server) orgSecuritySave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := "La política está apagada."
	if on {
		msg = "Desde ahora quien no tenga una passkey o la verificación en dos pasos no abre los proyectos de la organización."
	}
	back := "/orgs/" + org.Slug + "/seguridad"
	err := s.accounts.SetStrongAuth(r.Context(), c, org, on)
	if err == nil && on {
		back, msg = s.trasEncender(r, c, org, back, msg)
	}
	s.finish(w, r, back, err, msg)
}
