package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/twofactor"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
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
	for k, v := range map[string]idioma.Texto{
		audit.TOTPEnabled:              textos.CuentasRegistroAudTOTPEnabled,
		audit.TOTPDisabled:             textos.CuentasRegistroAudTOTPDisabled,
		audit.TOTPFailed:               textos.CuentasRegistroAudTOTPFailed,
		audit.TOTPLocked:               textos.CuentasRegistroAudTOTPLocked,
		audit.TOTPLockedQuiet:          textos.CuentasRegistroAudTOTPLockedQuiet,
		audit.RecoveryCodeUsed:         textos.CuentasRegistroAudRecoveryCodeUsed,
		audit.RecoveryCodesRegenerated: textos.CuentasRegistroAudRecoveryCodesRegenerated,
		audit.SecondFactorRequired:     textos.CuentasRegistroAudSecondFactorRequired,
		audit.SecondFactorPassed:       textos.CuentasRegistroAudSecondFactorPassed,
		audit.OrgStrongAuthOn:          textos.CuentasRegistroAudOrgStrongAuthOn,
		audit.OrgStrongAuthOff:         textos.CuentasRegistroAudOrgStrongAuthOff,
		audit.OrgMadePrivate:           textos.CuentasRegistroAudOrgMadePrivate,
		audit.OrgMadePublic:            textos.CuentasRegistroAudOrgMadePublic,
	} {
		vbase.AuditText(k, v)
	}
}

// ---- modelos ----

// userFacing deja pasar al mensaje los errores de segundo factor que la persona debe leer.
func tfErr(ctx context.Context, err error) error {
	var locked *twofactor.LockedError
	var policy *twofactor.PolicyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &locked):
		return &accounts.Error{Kind: accounts.KindRate, Msg: auth.Mensaje(ctx, err), Retry: locked.RetryIn()} // finish: 429 con Retry-After
	case errors.As(err, &policy),
		errors.Is(err, twofactor.ErrInvalidCode), errors.Is(err, twofactor.ErrNotEnabled),
		errors.Is(err, twofactor.ErrAlreadyEnabled), errors.Is(err, twofactor.ErrNoEnrollment):
		return errString(auth.Mensaje(ctx, err))
	}
	return err
}

// ---- Ajustes → Dos pasos ----

func (s *Server) dosPasosVM(w http.ResponseWriter, r *http.Request, u store.User) (vcuentas.DosPasosVM, error) {
	ctx := r.Context()
	vm := vcuentas.DosPasosVM{Page: s.pageFor(w, r, u, textos.CuentasEntrarDosPasos.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasEntrarDosPasosMiga.T(ctx)}), Account: u.Handle, SoloAlta: authz.Narrowed(ctx, u.ID)}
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
	n, err := s.q.CountPasskeys(ctx, u.ID)
	if err != nil {
		return vm, err
	}
	vm.Passkeys = int(n)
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
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerDosPasos.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	noStore(w) // muestra la clave de configuración mientras el alta está en curso
	s.render(w, r, http.StatusOK, vcuentas.DosPasosPage(vm))
}

func (s *Server) dosPasosBegin(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	_, err := s.twofactor.Begin(r.Context(), u)
	s.finish(w, r, "/ajustes/dos-pasos", tfErr(r.Context(), err), "")
}

func (s *Server) dosPasosCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/ajustes/dos-pasos", s.twofactor.Cancel(r.Context(), u.ID), "")
}

// withCodes muestra los códigos de recuperación en la respuesta misma (nunca en una redirección ni en la URL).
func (s *Server) withCodes(w http.ResponseWriter, r *http.Request, u store.User, codes []string, title, seguir string) {
	vm, err := s.dosPasosVM(w, r, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerDosPasos.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	vm.Codes, vm.CodesTitle, vm.Seguir = codes, title, seguir
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.DosPasosPage(vm))
}

func (s *Server) dosPasosConfirm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) || s.codeRateLimited(w, r) {
		return
	}
	codes, err := s.twofactor.Confirm(r.Context(), u, formVal(r, "codigo"), c.IP)
	if err != nil {
		s.finish(w, r, "/ajustes/dos-pasos", tfErr(r.Context(), err), "")
		return
	}
	// Acaba de usar el factor nuevo en una sesión confirmada: no se le pide al instante siguiente.
	if err := s.auth.RaiseConfirmation(r.Context(), u.ID, sessionToken(r), auth.ProofTOTP); err != nil {
		slog.ErrorContext(r.Context(), "confirmar: no se pudo anotar el factor nuevo", "error", err)
	}
	s.withCodes(w, r, u, codes, textos.CuentasEntrarTusCodigos.T(r.Context()), s.takeFactorReturn(w, r, u.ID))
}

func (s *Server) dosPasosRegenerate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	codes, err := s.twofactor.RegenerateRecoveryCodes(r.Context(), u, c.IP)
	if err != nil {
		s.finish(w, r, "/ajustes/dos-pasos", tfErr(r.Context(), err), "")
		return
	}
	s.withCodes(w, r, u, codes, textos.CuentasEntrarCodigosNuevos.T(r.Context()), "")
}

func (s *Server) dosPasosDisable(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.twofactor.Disable(r.Context(), u, c.IP)
	s.finish(w, r, "/ajustes/dos-pasos", tfErr(r.Context(), err), textos.CuentasEntrarDosPasosApagado.T(r.Context()))
}

// codeRateLimited frena por IP los formularios que prueban códigos (además del bloqueo por cuenta).
func (s *Server) codeRateLimited(w http.ResponseWriter, r *http.Request) bool {
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		s.fail(w, r, http.StatusTooManyRequests, textos.CuentasEntrarDemasiadosTitulo.T(r.Context()), overRate(w, r, s.codeLimit, ip, codeTries.T(r.Context())))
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
	s.avisoSet(w, "aviso", textos.CuentasEntrarVerificacionEntra.T(r.Context()))
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
	return auth.Challenge{}, false
}

func viaText(ctx context.Context, via string) string {
	switch via {
	case "github":
		return textos.CuentasEntrarViaGitHub.T(ctx)
	case "google":
		return textos.CuentasEntrarViaGoogle.T(ctx)
	case "recuperacion":
		return textos.CuentasEntrarViaEnlace.T(ctx)
	case vbase.ViaEmail:
		return textos.CuentasEntrarViaCorreo.T(ctx)
	}
	return ""
}

func (s *Server) secondFactorForm(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.challengeFrom(w, r)
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SegundoFactorPage(vcuentas.SegundoFactorVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarDosPasos.T(r.Context()), Origin: s.origin}, Handle: ch.User.Handle, ViaText: viaText(r.Context(), ch.Via)}))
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
		s.render(w, r, code, vcuentas.SegundoFactorPage(vcuentas.SegundoFactorVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarDosPasos.T(r.Context()), Origin: s.origin}, Handle: ch.User.Handle, ViaText: viaText(r.Context(), ch.Via), Error: msg}))
	}
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		redo(http.StatusTooManyRequests, overRate(w, r, s.codeLimit, ip, codeTries.T(r.Context())))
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
		msg := auth.Mensaje(r.Context(), err)
		if tfErr(r.Context(), err) == err { // un fallo nuestro: no se muestra el detalle
			msg = textos.CuentasEntrarSinVerificar.T(r.Context())
		}
		redo(code, vbase.Capitalize(msg))
		return
	}
	if ch.Via == vbase.ViaEmail { // recuperar el acceso: el código no abre sesión, solo deja crear la passkey nueva
		if err := s.auth.TakeSecondFactor(r.Context(), ch.ID); err != nil {
			s.avisoSet(w, "aviso", textos.CuentasEntrarVerificacionEmpieza.T(r.Context()))
			http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
			return
		}
		s.audit.Log(r.Context(), audit.Event{ActorID: ch.User.ID, ActorKind: ch.User.Kind, Action: audit.SecondFactorPassed, ResourceKind: "user", ResourceID: ch.User.Handle, IP: clientIP(r),
			Detail: map[string]any{"método": string(method)}}) // idioma: no
		s.auth.SetCookie(w, secondFactorCookie, "", -1)
		s.grantRecovery(w, r, ch.User)
		return
	}
	user, token, err := s.auth.FinishSecondFactor(r.Context(), ch.ID, clientOf(r))
	if err != nil {
		s.auth.SetCookie(w, secondFactorCookie, "", -1)
		s.avisoSet(w, "aviso", textos.CuentasEntrarVerificacionEntra.T(r.Context()))
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.SecondFactorPassed, ResourceKind: "user", ResourceID: user.Handle, IP: clientIP(r),
		Detail: map[string]any{"método": string(method)}}) // idioma: no
	via := "auth.login." + ch.Via
	if ch.Via == "recuperacion" {
		via = audit.LoginRecovery // el aviso de seguridad sale de esta acción
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: via, ResourceKind: "user", ResourceID: user.Handle, IP: clientIP(r),
		Detail: map[string]any{"segundo_factor": string(method)}})
	s.auth.SetCookie(w, secondFactorCookie, "", -1)
	s.startSession(w, token)
	if method == twofactor.MethodRecovery {
		s.recoveryCodeNotice(w, r, user.ID)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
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

// ---- política de la organización ----

// strongAuthPending son las organizaciones que dejan fuera a la persona por no tener passkey ni dos pasos. Tampoco le llegan
// sus avisos (notify.Reader), así que se le dice al entrar. Solo nombres de organizaciones suyas, nunca de proyectos.
func (s *Server) strongAuthPending(ctx context.Context, u store.User) []string {
	own := rls.Maintenance(ctx, "aviso de dos pasos: las organizaciones de la propia persona") // idioma: no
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
	if org.RequireSso || org.SessionMaxHours != 0 || org.RequireStrongAuth {
		s.authz.Adelantar(r.Context(), actor, org.ID) // lo que miran los muros y después Can, en una ida (authz/juntar.go)
	}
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
	vm := vcuentas.StrongAuthWallVM{Page: vbase.Page{Title: textos.CuentasEntrarDosPasos.T(r.Context()), User: &u, Crumbs: []vbase.Crumb{{Label: org.Name}}}, Org: org,
		CanTurnOff: s.authz.Can(r.Context(), actor, authz.OrgSecurity, authz.OrgRes(org.ID))}
	if authz.Narrowed(r.Context(), u.ID) {
		vm.SSO, vm.SSOEnrol = true, s.ssoOnlyWayIn(r.Context(), u.ID, org.ID)
	}
	noStore(w)
	s.rememberFactorReturn(w, r, u.ID)
	setNotice(w, r, textos.CuentasEntrarOrgExigeDosPasosAv.T(r.Context()))
	s.render(w, r, http.StatusForbidden, vcuentas.StrongAuthWallPage(vm))
	return true
}

func (s *Server) failClosed(w http.ResponseWriter, r *http.Request, err error) bool {
	s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinPolitica.T(r.Context()), auth.Mensaje(r.Context(), err))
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
	base := s.orgBase(w, r, u, c, org, role, "seguridad", textos.CuentasEntrarSeguridad.T(r.Context()))
	vm := vcuentas.OrgSecurityVM{OrgVM: base, Report: rep, Domain: domain, AgentTokens: agents}
	if s.accounts.EnterpriseAdminOnly && !c.Actor.Admin {
		vm.EnterpriseClosed = accounts.Mensaje(r.Context(), accounts.EnterpriseClosed(s.accounts.Contact))
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgSecurityPage(vm))
}

func (s *Server) orgSecuritySave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := textos.CuentasEntrarPoliticaApagada.T(r.Context())
	if on {
		msg = textos.CuentasEntrarPoliticaEncendida.T(r.Context())
	}
	back := "/orgs/" + org.Slug + "/seguridad"
	err := s.accounts.SetStrongAuth(r.Context(), c, org, on)
	if err == nil && on {
		back, msg = s.trasEncender(r, c, org, back, msg)
	}
	s.finish(w, r, back, err, msg)
}
