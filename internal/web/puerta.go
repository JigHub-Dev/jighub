package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/notify"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La puerta para gente nueva y para quien perdió el acceso: crear cuenta según JIGHUB_SIGNUP (GitHub, Google o correo),
// usar una invitación y recuperar el acceso (docs/CUENTAS-Y-PERMISOS.md, «Alta y recuperación»). La lógica está en
// internal/auth/puerta.go.

func init() {
	vbase.AuditText(audit.LoginEmailRecovery, textos.CuentasRegistroAudLoginEmailRecovery)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.auth.MaxAccounts, s.auth.Signup = s.cfg.MaxAccounts, s.cfg.Signup
		s.auth.SignupDomains = s.cfg.SignupDomains
		s.auth.SignupsPerDay, s.accounts.SignupsPerDay = s.cfg.SignupsPerDay, s.cfg.SignupsPerDay
		s.accounts.NewDirectoryAccount, s.accounts.MaxAccounts = s.auth.DirectoryAccount, s.cfg.MaxAccounts
		g.HandleFunc("POST /registro/correo", s.codeStart(auth.CodeSignup))
		g.HandleFunc("GET /registro/codigo", s.codeView(auth.CodeSignup))
		g.HandleFunc("POST /registro/codigo", s.codeSubmit(auth.CodeSignup))
		g.HandleFunc("GET /registro/cuenta", s.signupAccountView)
		g.HandleFunc("POST /registro/cuenta/nombre", s.signupHandleCheck)
		g.HandleFunc("POST /registro/cuenta/inicio", s.signupAccountBegin)
		g.HandleFunc("POST /registro/cuenta/fin", s.signupAccountFinish)
		g.HandleFunc("POST /registro/invitacion", s.signupInvitation)
		g.HandleFunc("POST /recuperar/correo", s.codeStart(auth.CodeRecover))
		g.HandleFunc("GET /recuperar/codigo", s.codeView(auth.CodeRecover))
		g.HandleFunc("POST /recuperar/codigo", s.codeSubmit(auth.CodeRecover))
		g.HandleFunc("GET /recuperar/cuenta", s.recoverAccountsView)
		g.HandleFunc("POST /recuperar/cuenta", s.recoverAccountPick)
		g.HandleFunc("GET /recuperar/passkey", s.recoverPasskeyView)
		g.HandleFunc("POST /recuperar/passkey/inicio", s.recoverPasskeyBegin)
		g.HandleFunc("POST /recuperar/passkey/fin", s.recoverPasskeyFinish)
	})
}

// AccessMailer es el envío de correo de la instalación (*notify.Mailer): cuenta contra el cupo del día.
type AccessMailer interface {
	Deliver(ctx context.Context, class notify.Class, to, subject, body string) error
	HasRoom(ctx context.Context, class notify.Class) (bool, error)
	Hold(ctx context.Context, class notify.Class) error
}

// accessMail envía los correos de alta y recuperación después de contestar: quien pide un código espera lo mismo tenga o
// no tenga cuenta la dirección. Van con la clase de los códigos de acceso, la que más cupo del día puede usar. Si el cupo
// está gastado se dice antes de mirar la dirección, igual para todas.
type accessMail struct {
	mailer AccessMailer
	slots  chan struct{}
	wg     sync.WaitGroup
}

// SetAccessMail enciende el alta y la recuperación por correo. Sin correo saliente no se ofrecen.
func (s *Server) SetAccessMail(mailer AccessMailer) {
	s.accessMail = &accessMail{mailer: mailer, slots: make(chan struct{}, 8)}
}

// accessClass es la clase de cupo del correo de un código: las altas no usan lo reservado para recuperar.
func accessClass(purpose string) notify.Class {
	if purpose == auth.CodeSignup {
		return notify.ClassSignup
	}
	return notify.ClassCode
}

func (m *accessMail) enqueue(class notify.Class, msg auth.Mail) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer obs.Rescue("web.correo")
		m.slots <- struct{}{}
		defer func() { <-m.slots }()
		ctx, cancel := context.WithTimeout(rls.Maintenance(context.Background(), "correo de acceso: cupo del día"), time.Minute) // idioma: no
		defer cancel()
		var err error
		if msg.Silent {
			if err = m.mailer.Hold(ctx, class); errors.Is(err, notify.ErrDailyLimit) {
				err = nil
			}
		} else {
			err = m.mailer.Deliver(ctx, class, msg.To, msg.Subject, msg.Body)
		}
		if err != nil {
			slog.Warn("no se pudo enviar un correo de acceso", "error", err)
		}
	}()
}

// ---- volver a lo que se buscaba ----

// rememberFrom guarda adónde volver: la dirección pedida (`volver`) o, si no, la página de esta web desde la que se pulsó.
func (s *Server) rememberFrom(w http.ResponseWriter, r *http.Request) {
	if back := r.URL.Query().Get("volver"); vbase.SafeReturn(back) {
		s.rememberReturn(w, back)
		return
	}
	if _, err := r.Cookie(vbase.FreshReturnCookie); err == nil {
		http.SetCookie(w, &http.Cookie{Name: vbase.FreshReturnCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
		return
	}
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Scheme+"://"+ref.Host != s.origin {
		return
	}
	seg := strings.SplitN(strings.TrimPrefix(ref.Path, "/"), "/", 2)[0]
	switch seg {
	case "", "entrar", "registro", "recuperar", "salir", "static", "invitacion":
		return
	}
	if back := ref.RequestURI(); !vbase.PersonalLink(back) {
		s.rememberReturn(w, back)
	}
}

// rememberProtected guarda la página que pedía sesión antes de mandar a entrar. También la de un enlace seguido con hx-boost
// cuando la sesión venció; lo que una página abierta pide por su cuenta, no.
func (s *Server) rememberProtected(w http.ResponseWriter, r *http.Request) {
	if !paginaEntera(r) || r.URL.Path == "/" || r.URL.Path == "/proyectos" || r.URL.Path == "/bienvenida" {
		return
	}
	to, _ := askedURI(r) // de un aviso, sin la marca y con su ancla
	s.rememberReturn(w, to)
	http.SetCookie(w, &http.Cookie{Name: vbase.FreshReturnCookie, Value: "1", Path: "/", MaxAge: 30, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

// keepReturn alarga la memoria de la dirección mientras la persona espera el correo.
func (s *Server) keepReturn(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(vbase.ReturnCookie); err == nil {
		s.setReturnCookie(w, c.Value, 1800)
	}
}

// ---- crear cuenta ----

func (s *Server) signupVM(r *http.Request) vbase.SignupVM {
	policy := s.signupPolicy(r.Context())
	vm := vbase.SignupVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarCrearCuenta.T(r.Context()), Origin: s.origin, Signup: policy, Terms: s.terms(), Abuse: s.cfg.AbuseContact != ""}, Mail: s.accessMail != nil}
	if policy == auth.SignupOpen {
		full, err := s.auth.Full(r.Context())
		if err != nil {
			slog.ErrorContext(r.Context(), "puerta: no se pudo contar las cuentas", "error", err)
		}
		if vm.Full = full; full {
			vm.Mail = false
		} else {
			vm.Providers = s.providerLinks("")
		}
	}
	if policy == auth.SignupClosed {
		vm.Title = textos.CuentasEntrarNoSeAdmiten.T(r.Context())
	}
	return vm
}

// signupView es GET /registro cuando la instalación ya tiene dueño.
func (s *Server) signupView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(r); ok {
		back := r.URL.Query().Get("volver")
		if !vbase.SafeReturn(back) {
			back = "/"
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.rememberFrom(w, r)
	vm := s.signupVM(r)
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.noticeNoPasskeys(r.Context(), &vm.AuthPage)
	s.render(w, r, http.StatusOK, vbase.SignupPage(vm))
}

var inviteTokenRe = regexp.MustCompile(`jh_inv_[A-Za-z0-9_-]{8,100}`)

// signupInvitation abre la invitación pegada: un enlace entero o solo el código. Solo se usa el código; nunca se redirige
// a la dirección pegada.
func (s *Server) signupInvitation(w http.ResponseWriter, r *http.Request) {
	if !s.formOrFail(w, r) {
		return
	}
	token := inviteTokenRe.FindString(formVal(r, "invitacion"))
	if token == "" || s.signupPolicy(r.Context()) == auth.SignupClosed {
		vm := s.signupVM(r)
		vm.InviteError = textos.CuentasEntrarNoEsInvitacion.T(r.Context())
		s.render(w, r, http.StatusUnprocessableEntity, vbase.SignupPage(vm))
		return
	}
	http.Redirect(w, r, "/invitacion/"+token, http.StatusSeeOther)
}

// ---- el código por correo (alta y recuperación) ----

// mailAllowed dice si el correo se ofrece para ese propósito.
func (s *Server) mailAllowed(ctx context.Context, purpose string) bool {
	return s.accessMail != nil && (purpose == auth.CodeRecover || s.signupPolicy(ctx) == auth.SignupOpen)
}

func (s *Server) codeStart(purpose string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.mailAllowed(r.Context(), purpose) {
			s.notFound(w, r)
			return
		}
		if open, err := s.auth.SetupOpen(r.Context()); err != nil || open {
			http.Redirect(w, r, "/registro", http.StatusSeeOther)
			return
		}
		if !s.formOrFail(w, r) {
			return
		}
		cookie, _, next, _ := vbase.CodePaths(purpose)
		id, code, text, tight := s.requestCode(w, r, purpose)
		switch code {
		case 0:
		case http.StatusInternalServerError:
			return
		default:
			if purpose == auth.CodeSignup {
				vm := s.signupVM(r)
				vm.Email, vm.EmailError = formVal(r, "email"), text
				s.render(w, r, code, vbase.SignupPage(vm))
				return
			}
			vm := s.recoverVM(r)
			vm.Email, vm.EmailError = formVal(r, "email"), text
			s.render(w, r, code, vbase.RecoverPage(vm))
			return
		}
		s.auth.SetCookie(w, cookie, id.String(), auth.CodeTTL+auth.VerifiedTTL)
		s.keepReturn(w, r)
		if tight {
			// Es igual para cualquier dirección.
			s.avisoSet(w, "aviso", textos.CuentasEntrarPocosEnvios.T(r.Context()))
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
	}
}

// requestCode deja un código para la dirección del formulario y encola su correo. status 0: hecho; 500: ya contestado; otro:
// por qué no, para que lo enseñe quien llama. tight: hecho, pero puede que no salga porque quedan pocos envíos.
func (s *Server) requestCode(w http.ResponseWriter, r *http.Request, purpose string) (id uuid.UUID, status int, problem string, tight bool) {
	// Antes de mirar la dirección: ni el «no» ni el aviso dependen de ella.
	most := accessClass(purpose)
	if purpose == auth.CodeRecover {
		most = notify.ClassCodeFirst
	}
	room, err := s.accessMail.mailer.HasRoom(r.Context(), most)
	if err == nil && room && purpose == auth.CodeRecover {
		var rest bool
		rest, err = s.accessMail.mailer.HasRoom(r.Context(), notify.ClassCode)
		tight = !rest
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinMandarCodigo.T(r.Context()), auth.Mensaje(r.Context(), err))
		return id, http.StatusInternalServerError, "", false
	}
	var msg *auth.Mail
	if err = (&auth.Throttled{Of: auth.ErrNoMoreCodes, Wait: time.Until(time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour))}); room {
		id, msg, err = s.auth.StartEmailCode(r.Context(), auth.EmailRequest{Purpose: purpose, Email: formVal(r, "email"), IP: clientIP(r),
			BaseURL: s.cfg.BaseURL, BlockedDomains: s.cfg.SignupBlockedDomains, Tight: &tight})
	}
	if err != nil {
		status = http.StatusUnprocessableEntity
		switch {
		case errors.Is(err, auth.ErrBadEmail), errors.Is(err, auth.ErrDisposable):
		case errors.Is(err, auth.ErrThrottled), errors.Is(err, auth.ErrNoMoreCodes), errors.Is(err, auth.ErrDayFull):
			status = limitStatus(w, r, err, http.StatusTooManyRequests)
		case errors.Is(err, auth.ErrFull):
			status = http.StatusForbidden
		default:
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinMandarCodigo.T(r.Context()), auth.Mensaje(r.Context(), err))
			return id, http.StatusInternalServerError, "", false
		}
		s.rechazo(r, auth.DoorReason(err))
		problem = vbase.Capitalize(auth.Mensaje(r.Context(), err)) + "."
		if purpose == auth.CodeRecover && errors.Is(err, auth.ErrThrottled) {
			problem += textos.CuentasEntrarEnlaceSigue.T(r.Context())
		}
		return id, status, problem, false
	}
	if msg != nil {
		class := accessClass(purpose)
		if msg.First {
			class = notify.ClassCodeFirst
		}
		s.accessMail.enqueue(class, *msg)
	}
	return id, 0, "", tight
}

// pendingCode es el código que este navegador pidió; sin él, o vencido, manda a empezar de nuevo.
func (s *Server) pendingCode(w http.ResponseWriter, r *http.Request, purpose string) (id uuid.UUID, email string, verified, ok bool) {
	cookie, start, _, _ := vbase.CodePaths(purpose)
	if c, err := r.Cookie(cookie); err == nil {
		if id, err = uuid.Parse(c.Value); err == nil {
			if email, verified, err = s.auth.PendingEmail(r.Context(), id, purpose); err == nil {
				return id, email, verified, true
			}
		}
		s.auth.SetCookie(w, cookie, "", -1)
		s.avisoSet(w, "aviso", textos.CuentasEntrarPideOtro.T(r.Context()))
	}
	http.Redirect(w, r, start, http.StatusSeeOther)
	return id, "", false, false
}

func (s *Server) renderCode(w http.ResponseWriter, r *http.Request, status int, purpose, email, problem string) {
	noStore(w)
	page := vbase.AuthPage{Title: textos.CuentasEntrarRevisaCorreo.T(r.Context()), Origin: s.origin}
	page.NoticeKind, page.Notice = s.avisoTake(w, r)
	s.render(w, r, status, vbase.EmailCodePage(vbase.EmailCodeVM{AuthPage: page, Purpose: purpose, Email: email, Error: problem}))
}

func (s *Server) codeView(purpose string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, email, verified, ok := s.pendingCode(w, r, purpose)
		if !ok {
			return
		}
		if _, _, _, next := vbase.CodePaths(purpose); verified {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		s.renderCode(w, r, http.StatusOK, purpose, email, "")
	}
}

func (s *Server) codeSubmit(purpose string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, email, _, ok := s.pendingCode(w, r, purpose)
		if !ok || !s.formOrFail(w, r) {
			return
		}
		cookie, start, _, next := vbase.CodePaths(purpose)
		err := s.auth.CheckEmailCode(r.Context(), id, purpose, formVal(r, "codigo"), clientIP(r))
		if reason := auth.DoorReason(err); reason != "" {
			s.rechazo(r, reason)
		}
		switch {
		case err == nil:
		case errors.Is(err, auth.ErrBadCode):
			s.renderCode(w, r, http.StatusUnprocessableEntity, purpose, email, textos.CuentasEntrarCodigoNoEs.T(r.Context()))
			return
		case errors.Is(err, auth.ErrThrottled):
			s.renderCode(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), purpose, email, vbase.Capitalize(auth.Mensaje(r.Context(), err))+".")
			return
		case errors.Is(err, auth.ErrCodeExpired):
			s.auth.SetCookie(w, cookie, "", -1)
			s.avisoSet(w, "aviso", textos.CuentasEntrarCodigoYaNo.T(r.Context()))
			http.Redirect(w, r, start, http.StatusSeeOther)
			return
		default:
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinComprobarCod.T(r.Context()), auth.Mensaje(r.Context(), err))
			return
		}
		s.codeProven(w, r, purpose, id, next)
	}
}

// codeProven sigue después de demostrar la dirección, con el código escrito o con el enlace del correo.
func (s *Server) codeProven(w http.ResponseWriter, r *http.Request, purpose string, id uuid.UUID, next string) {
	s.keepReturn(w, r)
	if purpose == auth.CodeRecover {
		if list, err := s.auth.RecoveryCandidates(r.Context(), id); err == nil && len(list) == 1 {
			s.proceedRecovery(w, r, id, list[0].ID)
			return
		}
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// recoverByMailLink es el botón del enlace que va en el correo de recuperación (handlers_auth.go).
func (s *Server) recoverByMailLink(w http.ResponseWriter, r *http.Request, token string) {
	id, err := s.auth.UseMailLink(r.Context(), token, clientIP(r))
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrThrottled):
		s.fail(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), textos.CuentasEntrarDemasiadosTitulo.T(r.Context()), vbase.Capitalize(auth.Mensaje(r.Context(), err))+".")
		return
	case errors.Is(err, auth.ErrCodeExpired), errors.Is(err, auth.ErrBadCode):
		s.rechazo(r, auth.DoorReason(err))
		s.recoveryLinkGone(w, r, textos.CuentasEntrarEnlaceUnDia.T(r.Context()))
		return
	default:
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinComprobarEnl.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	cookie, _, _, next := vbase.CodePaths(auth.CodeRecover)
	s.auth.SetCookie(w, cookie, id.String(), auth.VerifiedTTL)
	s.codeProven(w, r, auth.CodeRecover, id, next)
}

// recoveryLinkGone es la página de un enlace de recuperación que ya no sirve, con por dónde pedir otro.
func (s *Server) recoveryLinkGone(w http.ResponseWriter, r *http.Request, detail string) {
	ctx := r.Context()
	vm := s.errorVM(r, http.StatusUnauthorized, textos.CuentasEntrarEnlaceNoSirve.T(ctx), detail, "")
	vm.Links = []vbase.ErrLink{{Label: textos.CuentasEntrarRecuperar.T(ctx), Href: recoverPath}}
	s.renderError(w, r, vm)
}

// ---- alta con correo: nombre de usuario y passkey ----

func (s *Server) signupAccountView(w http.ResponseWriter, r *http.Request) {
	_, email, verified, ok := s.pendingCode(w, r, auth.CodeSignup)
	if !ok {
		return
	}
	if !verified {
		http.Redirect(w, r, "/registro/codigo", http.StatusSeeOther)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.SignupAccountPage(vbase.SignupAccountVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarEligeUsuario.T(r.Context()), Origin: s.origin, Terms: s.terms()}, Email: email}))
}

// signupRequest lee lo que mandan los pasos del alta con correo y el código que este navegador confirmó.
func (s *Server) signupRequest(w http.ResponseWriter, r *http.Request) (req beginRequest, code uuid.UUID, ok bool) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		s.rechazo(r, "peticion")
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarPeticionIlegible.T(r.Context())})
		return req, code, false
	}
	c, err := r.Cookie(vbase.SignupCodeCookie)
	if err != nil || !s.mailAllowed(r.Context(), auth.CodeSignup) {
		s.rechazo(r, "sin-cookie")
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarAltaOtroCorreo.T(r.Context())})
		return req, code, false
	}
	code, _ = uuid.Parse(c.Value)
	return req, code, true
}

// HandleAnswer es la respuesta a la comprobación del usuario mientras se escribe.
type handleAnswer struct {
	Name       string `json:"nombre"`
	Free       bool   `json:"libre"`
	Text       string `json:"texto"`
	Suggestion string `json:"sugerencia"`
}

func handleText(ctx context.Context, raw string, c auth.HandleCheck) string {
	switch c.Reason {
	case "":
		if c.Name != strings.TrimSpace(raw) {
			return textos.CuentasEntrarQuedaraComo.T(ctx, c.Name)
		}
		return textos.CuentasEntrarEstaLibre.T(ctx, c.Name)
	case accounts.HandleTaken:
		return textos.CuentasEntrarYaEnUso.T(ctx, c.Name)
	case accounts.HandleReserved:
		return textos.CuentasEntrarReservado.T(ctx, c.Name)
	}
	if strings.Contains(raw, "@") {
		return textos.CuentasEntrarUsuarioNoCorreo.T(ctx)
	}
	return textos.CuentasEntrarUsuarioFormato.T(ctx)
}

func (s *Server) signupHandleCheck(w http.ResponseWriter, r *http.Request) {
	req, code, ok := s.signupRequest(w, r)
	if !ok {
		return
	}
	got, err := s.auth.CheckHandle(r.Context(), code, req.Handle, clientIP(r))
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	noStore(w)
	s.writeJSON(w, http.StatusOK, handleAnswer{Name: got.Name, Free: got.Reason == "", Text: handleText(r.Context(), req.Handle, got), Suggestion: got.Suggestion})
}

func (s *Server) signupAccountBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		s.rechazo(r, "frecuencia")
		return
	}
	req, code, ok := s.signupRequest(w, r)
	if !ok {
		return
	}
	id, creation, err := s.auth.BeginEmailAccount(r.Context(), code, req.Handle, req.DisplayName, clientIP(r))
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, creation)
}

// rechazo anota por qué no pasó un paso de la puerta: un código corto, nunca lo escrito ni el correo.
func (s *Server) rechazo(r *http.Request, motivo string, attrs ...any) {
	slog.InfoContext(r.Context(), "puerta: paso rechazado", append([]any{"ruta", r.URL.Path, "motivo", motivo}, attrs...)...)
}

// doorError contesta en JSON a las ceremonias de la puerta: lo que es culpa de lo pedido se dice; un fallo nuestro, no.
func (s *Server) doorError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrSinPasskeys) {
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	reason := auth.DoorReason(err)
	if reason == "" {
		status := http.StatusInternalServerError
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusServiceUnavailable
		}
		slog.ErrorContext(r.Context(), "puerta: fallo", "ruta", r.URL.Path, "error", err)
		s.writeJSON(w, status, map[string]string{"error": textos.CuentasEntrarSinTerminar.T(r.Context())})
		return
	}
	status := http.StatusBadRequest
	switch reason {
	case "frecuencia":
		status = limitStatus(w, r, err, http.StatusTooManyRequests)
	case accounts.HandleTaken:
		status = http.StatusConflict
	case "lleno":
		status = http.StatusForbidden
	case "lleno-hoy":
		status = limitStatus(w, r, err, http.StatusTooManyRequests)
	}
	if detail := auth.PasskeyDetail(err); detail != "" {
		s.rechazo(r, reason, "detalle", detail)
	} else {
		s.rechazo(r, reason)
	}
	msg := auth.Mensaje(r.Context(), err)
	if reason == "passkey" { // lo que añade la biblioteca es técnico
		msg = auth.Mensaje(r.Context(), auth.ErrPasskey)
	}
	s.writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) signupAccountFinish(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil || !s.mailAllowed(r.Context(), auth.CodeSignup) {
		s.rechazo(r, "sin-cookie")
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarAltaOtroCorreo.T(r.Context())})
		return
	}
	user, token, err := s.auth.FinishEmailAccount(r.Context(), id, r, clientOf(r), nil)
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.newAccount(r, user, viaSignupEmail)
	s.auth.SetCookie(w, vbase.SignupCodeCookie, "", -1)
	s.startSession(w, token)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": newAccountDest(r)})
}

// ---- recuperar el acceso ----

func (s *Server) recoverVM(r *http.Request) vbase.RecoverVM {
	_, signed := s.currentUser(r)
	return vbase.RecoverVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarRecuperar.T(r.Context()), Origin: s.origin, Providers: s.providerLinks("")}, Mail: s.accessMail != nil, SignedIn: signed}
}

// recoverView es GET /recuperar sin enlace: las formas de volver a entrar.
func (s *Server) recoverView(w http.ResponseWriter, r *http.Request) {
	if open, _ := s.auth.SetupOpen(r.Context()); open {
		http.Redirect(w, r, "/registro", http.StatusSeeOther)
		return
	}
	vm := s.recoverVM(r)
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.noticeNoPasskeys(r.Context(), &vm.AuthPage)
	s.render(w, r, http.StatusOK, vbase.RecoverPage(vm))
}

func (s *Server) recoverAccountsView(w http.ResponseWriter, r *http.Request) {
	id, _, _, ok := s.pendingCode(w, r, auth.CodeRecover)
	if !ok {
		return
	}
	list, err := s.auth.RecoveryCandidates(r.Context(), id)
	if err != nil || len(list) == 0 {
		http.Redirect(w, r, "/recuperar/codigo", http.StatusSeeOther)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.RecoverAccountsPage(vbase.RecoverAccountsVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarEligeCuenta.T(r.Context()), Origin: s.origin}, Accounts: list}))
}

func (s *Server) recoverAccountPick(w http.ResponseWriter, r *http.Request) {
	id, _, _, ok := s.pendingCode(w, r, auth.CodeRecover)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	user, err := uuid.Parse(formVal(r, "cuenta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.proceedRecovery(w, r, id, user)
}

// proceedRecovery gasta el código ya escrito. Con dos pasos activados pide antes el código de la app o uno de recuperación.
func (s *Server) proceedRecovery(w http.ResponseWriter, r *http.Request, code, user uuid.UUID) {
	ctx := r.Context()
	u, err := s.auth.SpendRecoveryCode(ctx, code, user)
	if err != nil {
		s.avisoSet(w, "aviso", textos.CuentasEntrarRecuperaEmpieza.T(r.Context()))
		http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
		return
	}
	s.auth.SetCookie(w, vbase.RecoverCodeCookie, "", -1)
	need, err := s.auth.SecondFactorRequired(ctx, u.ID)
	if err == nil && need {
		var pending uuid.UUID
		if pending, err = s.auth.BeginSecondFactor(ctx, u, vbase.ViaEmail, clientIP(r)); err == nil {
			s.beginSecondFactorPage(w, r, pending)
			return
		}
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinRecuperar.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	s.grantRecovery(w, r, u)
}

func (s *Server) grantRecovery(w http.ResponseWriter, r *http.Request, u store.User) {
	grant, err := s.auth.GrantRecovery(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinRecuperar.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	s.auth.SetCookie(w, vbase.RecoverCookie, grant.String(), 10*time.Minute)
	http.Redirect(w, r, "/recuperar/passkey", http.StatusSeeOther)
}

func (s *Server) grantFrom(r *http.Request) (uuid.UUID, bool) {
	c, err := r.Cookie(vbase.RecoverCookie)
	if err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(c.Value)
	return id, err == nil
}

func (s *Server) recoverPasskeyView(w http.ResponseWriter, r *http.Request) {
	grant, ok := s.grantFrom(r)
	var u store.User
	var err error
	if ok {
		u, err = s.auth.RecoveryGrant(r.Context(), grant)
	}
	if !ok || err != nil {
		s.avisoSet(w, "aviso", textos.CuentasEntrarRecuperaEmpieza.T(r.Context()))
		http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.RecoverPasskeyPage(vbase.RecoverPasskeyVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarNuevaPasskey.T(r.Context()), Origin: s.origin}, Handle: u.Handle}))
}

func (s *Server) recoverPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	grant, ok := s.grantFrom(r)
	if !ok {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarRecuperaEmpieza2.T(r.Context())})
		return
	}
	id, creation, err := s.auth.BeginRecoveryPasskey(r.Context(), grant)
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, creation)
}

func (s *Server) recoverPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	grant, ok := s.grantFrom(r)
	id, err := s.ceremonyID(r)
	if !ok || err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarRecuperaEmpieza2.T(r.Context())})
		return
	}
	_, token, err := s.auth.FinishRecoveryPasskey(r.Context(), id, grant, r, clientOf(r))
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.auth.SetCookie(w, vbase.RecoverCookie, "", -1)
	s.startSession(w, token)
	s.avisoSet(w, "ok", textos.CuentasEntrarPasskeyYAsegura.T(r.Context()))
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": "/ajustes/seguridad"})
}
