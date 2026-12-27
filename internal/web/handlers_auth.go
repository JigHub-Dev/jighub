package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/arranque"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

type beginRequest struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
	Codigo      string `json:"codigo"` // solo para la primera cuenta (internal/arranque)
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	back := r.URL.Query().Get("volver")
	if _, ok := s.currentUser(r); ok {
		if !vbase.SafeReturn(back) {
			back = "/"
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	_, gated := r.Cookie(vbase.FreshReturnCookie) // antes de rememberFrom, que la gasta
	s.rememberFrom(w, r)                          // la usa /proyectos al terminar la entrada (volver.go)
	if open, _ := s.auth.SetupOpen(r.Context()); open {
		http.Redirect(w, r, "/registro", http.StatusSeeOther)
		return
	}
	pg := vbase.AuthPage{Title: textos.ComunEntrar.T(r.Context()), Origin: s.origin, Providers: s.providerLinks(""), SSO: s.ssoAvailable(r.Context()), Terms: s.terms(), Abuse: s.cfg.AbuseContact != ""}
	pg.NoticeKind, pg.Notice = s.avisoTake(w, r)
	pg.Signup = s.signupPolicy(r.Context())
	pg.NoPasskeys = !s.auth.Passkeys()
	pg.Gated = gated == nil && pg.Notice == ""
	s.render(w, r, http.StatusOK, vtrabajo.LoginPage(pg))
}

func (s *Server) setupForm(w http.ResponseWriter, r *http.Request) {
	open, err := s.auth.SetupOpen(r.Context())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinBase.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	if !open {
		s.signupView(w, r)
		return
	}
	pg := vbase.AuthPage{Title: textos.CuentasEntrarCrearDueno.T(r.Context()), Origin: s.origin}
	pg.NoticeKind, pg.Notice = s.avisoTake(w, r)
	pg.NoPasskeys = !s.auth.Passkeys()
	if c := r.URL.Query().Get("codigo"); len(c) <= 64 {
		pg.Codigo = c
	}
	s.render(w, r, http.StatusOK, vtrabajo.SetupPage(pg))
}

// noticeNoPasskeys avisa, en las pantallas que acaban pidiendo una passkey, de que aquí no las hay.
func (s *Server) noticeNoPasskeys(ctx context.Context, pg *vbase.AuthPage) {
	if !s.auth.Passkeys() && pg.Notice == "" {
		pg.NoticeKind, pg.Notice = "aviso", auth.Mensaje(ctx, auth.ErrSinPasskeys)
	}
}

var errCeremonyMissing = idioma.NuevoError(textos.CuentasEntrarFaltaCeremonia)

func (s *Server) ceremonyID(r *http.Request) (uuid.UUID, error) {
	c, err := r.Cookie(auth.CeremonyCookie)
	if err != nil {
		return uuid.Nil, errCeremonyMissing
	}
	id, err := uuid.Parse(c.Value)
	if err != nil {
		return uuid.Nil, errCeremonyMissing
	}
	return id, nil
}

func (s *Server) rateLimited(w http.ResponseWriter, r *http.Request) bool {
	if ip := clientIP(r); !s.limit.allow(ip) {
		s.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": overRate(w, r, s.limit, ip, entryTries.T(r.Context()))})
		return true
	}
	return false
}

func (s *Server) setupBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	var req beginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEntrarPeticionIlegible.T(r.Context())})
		return
	}
	// La primera cuenta manda sobre toda la instalación: solo la crea quien puede leer el registro del servidor.
	open, err := s.auth.SetupOpen(r.Context())
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(r.Context(), textos.CuentasEntrarPasskeySinEmpezar.T(r.Context()), err)})
		return
	}
	if open && s.auth.Passkeys() && !arranque.CodigoVale(s.codigoRegistro, req.Codigo) {
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": textos.RegistroCodigoNoVale.T(r.Context())})
		return
	}
	id, creation, err := s.auth.BeginRegistration(r.Context(), req.Handle, req.DisplayName)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, auth.ErrSetupClosed) {
			code = http.StatusConflict
		}
		s.ceremonyFail(w, r, code, err, textos.CuentasEntrarPasskeySinEmpezar.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*60*1e9)
	s.writeJSON(w, http.StatusOK, creation)
}

func (s *Server) setupFinish(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	user, token, err := s.auth.FinishRegistration(r.Context(), id, r, clientOf(r))
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, auth.ErrSetupClosed) {
			code = http.StatusConflict
		}
		s.ceremonyFail(w, r, code, err, textos.CuentasEntrarPasskeySinTerminar.T(r.Context()))
		return
	}
	if err := s.q.AddOrgMember(r.Context(), store.AddOrgMemberParams{OrgID: s.org.ID, UserID: user.ID, Role: "owner"}); err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(r.Context(), textos.CuentasEntrarSinOrganizacion.T(r.Context()), err)})
		return
	}
	if err := arranque.Marcar(s.cfg.DataDir); err != nil {
		slog.WarnContext(r.Context(), "no se pudo apuntar en la carpeta de datos que la instalación ya tiene cuentas", "error", err)
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.SignUp, ResourceKind: "user", ResourceID: user.Handle, IP: clientIP(r),
		Detail: map[string]any{"proveedor": "passkey", "primero": true}})
	s.startSession(w, token)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": newAccountDest(r)})
}

func (s *Server) loginBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	id, assertion, err := s.auth.BeginLogin(r.Context())
	if err != nil {
		s.ceremonyFail(w, r, http.StatusInternalServerError, err, textos.CuentasEntrarSinEmpezarFallo.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*60*1e9)
	s.writeJSON(w, http.StatusOK, assertion)
}

func (s *Server) loginFinish(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	u, token, err := s.auth.FinishLogin(r.Context(), id, r, clientOf(r))
	if err != nil {
		s.audit.Log(r.Context(), audit.Event{Action: audit.LoginFailed, ResourceKind: "auth", ResourceID: "passkey", Result: audit.Denied, IP: clientIP(r),
			Detail: map[string]any{"motivo": err.Error()}})
		s.ceremonyFail(w, r, http.StatusUnauthorized, err, textos.CuentasEntrarPasskeySinTerminar.T(r.Context()))
		return
	}
	s.audit.Log(r.Context(), audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.LoginPasskey, ResourceKind: "user", ResourceID: u.Handle, IP: clientIP(r)})
	s.startSession(w, token)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": "/"})
}

func (s *Server) startSession(w http.ResponseWriter, token string) {
	s.auth.SetCookie(w, auth.CookieName, token, auth.SessionTTL())
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
}

// recoverPath es la dirección del enlace de un solo uso de `jighub admin enlace`.
const recoverPath = "/recuperar"

// recover es GET (y HEAD) /recuperar. Con enlace solo enseña el botón: los antivirus y filtros de correo abren los enlaces
// antes que la persona, así que no lo gasta ni lo comprueba (la pantalla es la misma sirva o no). Sin enlace, enseña las
// formas de recuperar el acceso (puerta.go).
func (s *Server) recover(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("t")
	if token == "" {
		s.recoverView(w, r)
		return
	}
	privateLink(w)
	var account string
	mail := auth.IsMailLink(token)
	if mail {
		handles, err := s.auth.MailLinkAccounts(r.Context(), token)
		if err != nil {
			slog.WarnContext(r.Context(), "no se pudo leer de quién es un enlace de recuperación", "error", err)
		}
		account = strings.Join(handles, ", ")
	}
	s.render(w, r, http.StatusOK, vbase.RecoverLinkPage(token, mail, account))
}

// privateLink marca una respuesta que lleva un enlace de un solo uso: no se guarda y como referente sale solo el origen.
// No es «no-referrer»: con él el navegador manda «Origin: null» y el botón no pasaría la comprobación de origen.
func privateLink(w http.ResponseWriter) {
	noStore(w)
	w.Header().Set("Referrer-Policy", "strict-origin")
}

// recoverLink es el botón de esa pantalla: gasta el enlace y abre sesión. El token viaja en el cuerpo, así que no queda en
// la dirección.
func (s *Server) recoverLink(w http.ResponseWriter, r *http.Request) {
	privateLink(w)
	if s.entryLimited(w, r) {
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	if t := r.PostForm.Get("t"); auth.IsMailLink(t) && s.accessMail != nil {
		s.recoverByMailLink(w, r, t)
		return
	}
	ru, token, pending, err := s.auth.UseRecovery(r.Context(), r.PostForm.Get("t"), clientOf(r))
	if err == nil && pending != uuid.Nil { // la cuenta tiene verificación en dos pasos: sin sesión hasta presentar el código
		s.beginSecondFactorPage(w, r, pending)
		return
	}
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{ActorID: ru.ID, ActorKind: ru.Kind, Action: audit.LoginRecovery, ResourceKind: "user", ResourceID: ru.Handle, IP: clientIP(r)})
	}
	if err != nil {
		s.audit.Log(r.Context(), audit.Event{Action: audit.LoginFailed, ResourceKind: "auth", ResourceID: "recuperacion", Result: audit.Denied, IP: clientIP(r)})
		s.recoveryLinkGone(w, r, textos.CuentasEntrarEnlaceQuince.T(r.Context()))
		return
	}
	s.startSession(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.CookieName); err == nil {
		if u, uerr := s.auth.UserFor(r.Context(), c.Value); uerr == nil {
			s.audit.Log(r.Context(), audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.Logout, ResourceKind: "user", ResourceID: u.Handle, IP: clientIP(r)})
		}
		_ = s.auth.EndSession(r.Context(), c.Value)
	}
	s.dropSSOSwitch(w, r)
	s.auth.SetCookie(w, auth.CookieName, "", -1)
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}
