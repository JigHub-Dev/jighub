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
)

// La puerta para gente nueva y para quien perdió el acceso: crear cuenta según JIGHUB_SIGNUP (GitHub, Google o correo),
// usar una invitación y recuperar el acceso (docs/CUENTAS-Y-PERMISOS.md, «Alta y recuperación»). La lógica está en
// internal/auth/puerta.go.

const (
	signupCodeCookie  = "jighub_codigo_alta"
	recoverCodeCookie = "jighub_codigo_recuperar"
	recoverCookie     = "jighub_recuperar"
	// freshReturnCookie marca que la dirección a la que volver la acaba de dejar una ruta protegida: la página desde la que
	// se pulsó no la pisa.
	freshReturnCookie = "jighub_volver_reciente"

	// viaEmail es la entrada por código de correo en la verificación en dos pasos.
	viaEmail = "correo"
)

func init() {
	auditLabels[audit.LoginEmailRecovery] = "Recuperó el acceso con un código por correo"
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

// tightNotice se enseña al recuperar cuando quedan pocos envíos. Es igual para cualquier dirección.
const tightNotice = "Hoy quedan pocos envíos de correo. Si la dirección es de una cuenta que no había pedido hoy varios códigos, le saldrá igual; " +
	"si no llega en unos minutos, hoy ya no va a salir: vuelve a probar mañana."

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
		ctx, cancel := context.WithTimeout(rls.Maintenance(context.Background(), "correo de acceso: cupo del día"), time.Minute)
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
	if back := r.URL.Query().Get("volver"); safeReturn(back) {
		s.rememberReturn(w, back)
		return
	}
	if _, err := r.Cookie(freshReturnCookie); err == nil {
		http.SetCookie(w, &http.Cookie{Name: freshReturnCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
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
	s.rememberReturn(w, ref.RequestURI())
}

// rememberProtected guarda la página que pedía sesión antes de mandar a entrar.
func (s *Server) rememberProtected(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path == "/proyectos" || r.URL.Path == "/bienvenida" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return
	}
	s.rememberReturn(w, r.URL.RequestURI())
	http.SetCookie(w, &http.Cookie{Name: freshReturnCookie, Value: "1", Path: "/", MaxAge: 30, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

// keepReturn alarga la memoria de la dirección mientras la persona espera el correo.
func (s *Server) keepReturn(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(returnCookie); err == nil {
		s.setReturnCookie(w, c.Value, 1800)
	}
}

// ---- crear cuenta ----

// SignupVM es la pantalla de crear cuenta.
type SignupVM struct {
	AuthPage
	Mail        bool // se puede crear con un código al correo
	Full        bool // el registro abierto llegó a su tope de cuentas
	Email       string
	EmailError  string
	InviteError string
}

func (s *Server) signupVM(r *http.Request) SignupVM {
	policy := s.signupPolicy(r.Context())
	vm := SignupVM{AuthPage: AuthPage{Title: "Crear una cuenta", Origin: s.origin, Signup: policy, Terms: s.terms(), Abuse: s.cfg.AbuseContact != ""}, Mail: s.accessMail != nil}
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
		vm.Title = "No se admiten cuentas nuevas"
	}
	return vm
}

// signupView es GET /registro cuando la instalación ya tiene dueño.
func (s *Server) signupView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(r); ok {
		back := r.URL.Query().Get("volver")
		if !safeReturn(back) {
			back = "/proyectos"
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.rememberFrom(w, r)
	vm := s.signupVM(r)
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, signupPage(vm))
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
		vm.InviteError = "Eso no es un enlace ni un código de invitación. Empieza por «jh_inv_» o es una dirección que acaba así."
		s.render(w, r, http.StatusUnprocessableEntity, signupPage(vm))
		return
	}
	http.Redirect(w, r, "/invitacion/"+token, http.StatusSeeOther)
}

// ---- el código por correo (alta y recuperación) ----

// EmailCodeVM es la pantalla donde se escribe el código recibido.
type EmailCodeVM struct {
	AuthPage
	Purpose string
	Email   string
	Error   string
}

func codePaths(purpose string) (cookie, start, code, next string) {
	if purpose == auth.CodeSignup {
		return signupCodeCookie, "/registro", "/registro/codigo", "/registro/cuenta"
	}
	return recoverCodeCookie, "/recuperar", "/recuperar/codigo", "/recuperar/cuenta"
}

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
		cookie, _, next, _ := codePaths(purpose)
		id, code, text, tight := s.requestCode(w, r, purpose)
		switch code {
		case 0:
		case http.StatusInternalServerError:
			return
		default:
			if purpose == auth.CodeSignup {
				vm := s.signupVM(r)
				vm.Email, vm.EmailError = formVal(r, "email"), text
				s.render(w, r, code, signupPage(vm))
				return
			}
			vm := s.recoverVM(r)
			vm.Email, vm.EmailError = formVal(r, "email"), text
			s.render(w, r, code, recoverPage(vm))
			return
		}
		s.auth.SetCookie(w, cookie, id.String(), auth.CodeTTL+auth.VerifiedTTL)
		s.keepReturn(w, r)
		if tight {
			s.avisoSet(w, "aviso", tightNotice)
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos mandar el código", err.Error())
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
			s.fail(w, r, http.StatusInternalServerError, "No pudimos mandar el código", err.Error())
			return id, http.StatusInternalServerError, "", false
		}
		s.rechazo(r, auth.DoorReason(err))
		problem = capitalize(err.Error()) + "."
		if purpose == auth.CodeRecover && errors.Is(err, auth.ErrThrottled) {
			problem += " Si hoy ya te llegó un correo de recuperación, el enlace que trae sigue sirviendo."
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
	cookie, start, _, _ := codePaths(purpose)
	if c, err := r.Cookie(cookie); err == nil {
		if id, err = uuid.Parse(c.Value); err == nil {
			if email, verified, err = s.auth.PendingEmail(r.Context(), id, purpose); err == nil {
				return id, email, verified, true
			}
		}
		s.auth.SetCookie(w, cookie, "", -1)
		s.avisoSet(w, "aviso", "El código venció. Pide otro.")
	}
	http.Redirect(w, r, start, http.StatusSeeOther)
	return id, "", false, false
}

func codeAction(purpose string) string {
	_, _, code, _ := codePaths(purpose)
	return code
}

func (s *Server) renderCode(w http.ResponseWriter, r *http.Request, status int, purpose, email, problem string) {
	noStore(w)
	page := AuthPage{Title: "Revisa tu correo", Origin: s.origin}
	page.NoticeKind, page.Notice = s.avisoTake(w, r)
	s.render(w, r, status, emailCodePage(EmailCodeVM{AuthPage: page, Purpose: purpose, Email: email, Error: problem}))
}

func (s *Server) codeView(purpose string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, email, verified, ok := s.pendingCode(w, r, purpose)
		if !ok {
			return
		}
		if _, _, _, next := codePaths(purpose); verified {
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
		cookie, start, _, next := codePaths(purpose)
		err := s.auth.CheckEmailCode(r.Context(), id, purpose, formVal(r, "codigo"), clientIP(r))
		if reason := auth.DoorReason(err); reason != "" {
			s.rechazo(r, reason)
		}
		switch {
		case err == nil:
		case errors.Is(err, auth.ErrBadCode):
			s.renderCode(w, r, http.StatusUnprocessableEntity, purpose, email, "Ese código no es correcto. Revisa el último correo que te llegó.")
			return
		case errors.Is(err, auth.ErrThrottled):
			s.renderCode(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), purpose, email, capitalize(err.Error())+".")
			return
		case errors.Is(err, auth.ErrCodeExpired):
			s.auth.SetCookie(w, cookie, "", -1)
			s.avisoSet(w, "aviso", "Ese código ya no sirve: venció o se probó demasiadas veces. Pide otro.")
			http.Redirect(w, r, start, http.StatusSeeOther)
			return
		default:
			s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar el código", err.Error())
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
		s.fail(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), "Demasiados intentos", capitalize(err.Error())+".")
		return
	case errors.Is(err, auth.ErrCodeExpired), errors.Is(err, auth.ErrBadCode):
		s.rechazo(r, auth.DoorReason(err))
		s.fail(w, r, http.StatusUnauthorized, "Ese enlace ya no sirve", "El enlace del correo vale una vez y durante 24 horas. Pide otro código.")
		return
	default:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar el enlace", err.Error())
		return
	}
	cookie, _, _, next := codePaths(auth.CodeRecover)
	s.auth.SetCookie(w, cookie, id.String(), auth.VerifiedTTL)
	s.codeProven(w, r, auth.CodeRecover, id, next)
}

// ---- alta con correo: nombre de usuario y passkey ----

// SignupAccountVM es el último paso del alta con correo.
type SignupAccountVM struct {
	AuthPage
	Email string
}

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
	s.render(w, r, http.StatusOK, signupAccountPage(SignupAccountVM{AuthPage: AuthPage{Title: "Elige tu usuario", Origin: s.origin, Terms: s.terms()}, Email: email}))
}

// signupRequest lee lo que mandan los pasos del alta con correo y el código que este navegador confirmó.
func (s *Server) signupRequest(w http.ResponseWriter, r *http.Request) (req beginRequest, code uuid.UUID, ok bool) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		s.rechazo(r, "peticion")
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La petición no se entiende."})
		return req, code, false
	}
	c, err := r.Cookie(signupCodeCookie)
	if err != nil || !s.mailAllowed(r.Context(), auth.CodeSignup) {
		s.rechazo(r, "sin-cookie")
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "El alta venció: vuelve a escribir tu correo."})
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

func handleText(raw string, c auth.HandleCheck) string {
	switch c.Reason {
	case "":
		if c.Name != strings.TrimSpace(raw) {
			return "Quedará como «" + c.Name + "», que está libre."
		}
		return "«" + c.Name + "» está libre."
	case accounts.HandleTaken:
		return "«" + c.Name + "» ya está en uso o se parece demasiado a un nombre que existe."
	case accounts.HandleReserved:
		return "«" + c.Name + "» está reservado o se parece a un nombre reservado."
	}
	if strings.Contains(raw, "@") {
		return "El usuario es público: no puede ser una dirección de correo."
	}
	return "Usa de 2 a 39 letras, números o guiones, empezando por letra o número."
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
	s.writeJSON(w, http.StatusOK, handleAnswer{Name: got.Name, Free: got.Reason == "", Text: handleText(req.Handle, got), Suggestion: got.Suggestion})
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
	id, creation, err := s.auth.BeginEmailAccount(r.Context(), code, req.Handle, req.DisplayName)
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
	reason := auth.DoorReason(err)
	if reason == "" {
		status := http.StatusInternalServerError
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusServiceUnavailable
		}
		slog.ErrorContext(r.Context(), "puerta: fallo", "ruta", r.URL.Path, "error", err)
		s.writeJSON(w, status, map[string]string{"error": "No pudimos terminar: es un fallo nuestro. Vuelve a intentarlo en un momento."})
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
	msg := err.Error()
	if reason == "passkey" { // lo que añade la biblioteca es técnico
		msg = auth.ErrPasskey.Error()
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
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "El alta venció: vuelve a escribir tu correo."})
		return
	}
	user, token, err := s.auth.FinishEmailAccount(r.Context(), id, r, clientOf(r), nil)
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.newAccount(r, user, viaSignupEmail)
	s.auth.SetCookie(w, signupCodeCookie, "", -1)
	s.startSession(w, token)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": newAccountDest(r)})
}

// ---- recuperar el acceso ----

// RecoverVM es la página de recuperar el acceso.
type RecoverVM struct {
	AuthPage
	Mail       bool
	Email      string
	EmailError string
	SignedIn   bool
}

func (s *Server) recoverVM(r *http.Request) RecoverVM {
	_, signed := s.currentUser(r)
	return RecoverVM{AuthPage: AuthPage{Title: "Recuperar el acceso", Origin: s.origin, Providers: s.providerLinks("")}, Mail: s.accessMail != nil, SignedIn: signed}
}

// recoverView es GET /recuperar sin enlace: las formas de volver a entrar.
func (s *Server) recoverView(w http.ResponseWriter, r *http.Request) {
	if open, _ := s.auth.SetupOpen(r.Context()); open {
		http.Redirect(w, r, "/registro", http.StatusSeeOther)
		return
	}
	vm := s.recoverVM(r)
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, recoverPage(vm))
}

// RecoverAccountsVM es la elección de cuenta cuando una dirección demuestra varias.
type RecoverAccountsVM struct {
	AuthPage
	Accounts []store.User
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
	s.render(w, r, http.StatusOK, recoverAccountsPage(RecoverAccountsVM{AuthPage: AuthPage{Title: "Elige la cuenta", Origin: s.origin}, Accounts: list}))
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
		s.avisoSet(w, "aviso", "La recuperación venció. Empieza de nuevo.")
		http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
		return
	}
	s.auth.SetCookie(w, recoverCodeCookie, "", -1)
	need, err := s.auth.SecondFactorRequired(ctx, u.ID)
	if err == nil && need {
		var pending uuid.UUID
		if pending, err = s.auth.BeginSecondFactor(ctx, u, viaEmail, clientIP(r)); err == nil {
			s.beginSecondFactorPage(w, r, pending)
			return
		}
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos seguir con la recuperación", err.Error())
		return
	}
	s.grantRecovery(w, r, u)
}

func (s *Server) grantRecovery(w http.ResponseWriter, r *http.Request, u store.User) {
	grant, err := s.auth.GrantRecovery(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos seguir con la recuperación", err.Error())
		return
	}
	s.auth.SetCookie(w, recoverCookie, grant.String(), 10*time.Minute)
	http.Redirect(w, r, "/recuperar/passkey", http.StatusSeeOther)
}

func (s *Server) grantFrom(r *http.Request) (uuid.UUID, bool) {
	c, err := r.Cookie(recoverCookie)
	if err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(c.Value)
	return id, err == nil
}

// RecoverPasskeyVM es el último paso de recuperar: la passkey nueva.
type RecoverPasskeyVM struct {
	AuthPage
	Handle string
}

func (s *Server) recoverPasskeyView(w http.ResponseWriter, r *http.Request) {
	grant, ok := s.grantFrom(r)
	var u store.User
	var err error
	if ok {
		u, err = s.auth.RecoveryGrant(r.Context(), grant)
	}
	if !ok || err != nil {
		s.avisoSet(w, "aviso", "La recuperación venció. Empieza de nuevo.")
		http.Redirect(w, r, "/recuperar", http.StatusSeeOther)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, recoverPasskeyPage(RecoverPasskeyVM{AuthPage: AuthPage{Title: "Crea una passkey nueva", Origin: s.origin}, Handle: u.Handle}))
}

func (s *Server) recoverPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	grant, ok := s.grantFrom(r)
	if !ok {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La recuperación venció: empieza de nuevo."})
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
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La recuperación venció: empieza de nuevo."})
		return
	}
	_, token, err := s.auth.FinishRecoveryPasskey(r.Context(), id, grant, r, clientOf(r))
	if err != nil {
		s.doorError(w, r, err)
		return
	}
	s.auth.SetCookie(w, recoverCookie, "", -1)
	s.startSession(w, token)
	s.avisoSet(w, "ok", "Passkey añadida. Quita las que ya no tengas. Si alguien pudo entrar, usa «Asegurar la cuenta», más abajo.")
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": "/ajustes/seguridad"})
}
