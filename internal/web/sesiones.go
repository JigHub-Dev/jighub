package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Ajustes → Sesiones y aviso de acceso nuevo (docs/CUENTAS-Y-PERMISOS.md, «Sesiones y accesos nuevos»).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/sesiones", s.acct(s.sessionsView))
		g.HandleFunc("POST /ajustes/sesiones/cerrar-otras", s.acct(s.sessionsRevokeOthers))
		g.HandleFunc("POST /ajustes/sesiones/{id}/cerrar", s.acct(s.sessionRevoke))
	})
}

// clientOf es lo que jighub sabe de quien hace la petición: su user agent y su IP.
func clientOf(r *http.Request) auth.Client {
	return auth.Client{UserAgent: r.UserAgent(), IP: clientIP(r)}
}

// sessionToken es el token de la sesión de esta petición ("" si no hay cookie).
func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(auth.CookieName); err == nil {
		return c.Value
	}
	return ""
}

// SessionRow es una sesión activa en la pantalla.
type SessionRow struct {
	ID       string
	Device   string
	IP       string
	LastIP   string
	Created  time.Time
	LastSeen time.Time
	Current  bool
	New      bool
}

// SessionsVM es la pantalla Ajustes → Sesiones.
type SessionsVM struct {
	Page
	Sessions []SessionRow
	Others   int // sesiones que no son la de esta petición
	NewCount int // accesos desde dispositivos nuevos que todavía no habías visto
}

func (s *Server) sessionsView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	ctx := r.Context()
	vm := SessionsVM{Page: s.pageFor(w, r, u, "Sesiones", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Sesiones"})}
	list, err := s.auth.ListSessions(ctx, u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus sesiones", err.Error())
		return
	}
	for _, x := range list {
		vm.Sessions = append(vm.Sessions, SessionRow{
			ID: x.ID.String(), Device: x.Device, IP: x.IP, LastIP: x.LastIP, Created: x.Created, LastSeen: x.LastSeen,
			Current: x.Current, New: x.NewDevice,
		})
		if !x.Current {
			vm.Others++
		}
		if x.NewDevice {
			vm.NewCount++
		}
	}
	// Al abrir esta pantalla desde jighub los accesos nuevos quedan vistos y el aviso del shell deja de salir. Por un enlace de
	// fuera, no: ese aviso es de seguridad.
	if clickedInside(r) {
		if err := s.auth.MarkAlertsSeen(ctx, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos marcar los avisos como vistos", err.Error())
			return
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, sessionsPage(vm))
}

func (s *Server) sessionRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.finish(w, r, "/ajustes/sesiones", auth.ErrSessionNotFound, "")
		return
	}
	token := sessionToken(r)
	wasCurrent, err := s.auth.RevokeSession(r.Context(), u.ID, id, token, c.IP)
	switch {
	case err != nil:
		s.finish(w, r, "/ajustes/sesiones", err, "")
	case wasCurrent: // cerrar la propia sesión es salir
		s.auth.SetCookie(w, auth.CookieName, "", -1)
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
	default:
		s.finish(w, r, "/ajustes/sesiones", nil, "Sesión cerrada.")
	}
}

func (s *Server) sessionsRevokeOthers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	n, err := s.auth.RevokeOtherSessions(r.Context(), u.ID, sessionToken(r), c.IP)
	msg := "No había otras sesiones abiertas."
	switch {
	case n == 1:
		msg = "Se cerró 1 sesión."
	case n > 1:
		msg = "Se cerraron " + strconv.FormatInt(n, 10) + " sesiones."
	}
	s.finish(w, r, "/ajustes/sesiones", err, msg)
}

func newDevicesText(n int) string {
	if n == 1 {
		return "Se entró a tu cuenta desde un dispositivo que no conocíamos. Si no fuiste tú, ciérralo y cambia tus formas de entrar en Seguridad."
	}
	return strconv.Itoa(n) + " accesos desde dispositivos que no conocíamos. Si alguno no fue tuyo, ciérralo y cambia tus formas de entrar en Seguridad."
}

// ---- aviso de acceso nuevo en el shell ----

type ctxLoginAlerts struct{}

// withLoginAlerts pone en el contexto los avisos de acceso nuevo que la persona no ha visto, para el banner del shell. No sale
// en la sesión que originó el aviso: quien acaba de entrar desde el dispositivo nuevo no necesita que se lo digan.
func (s *Server) withLoginAlerts(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok || authz.Narrowed(r.Context(), u.ID) { // los accesos a la cuenta no se cuentan a una sesión de una organización
		return r
	}
	alerts, err := s.auth.PendingAlerts(r.Context(), u.ID, sessionToken(r))
	if err != nil || len(alerts) == 0 {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), ctxLoginAlerts{}, alerts))
}

// loginBanner arma el banner del shell a partir de los avisos del contexto; nil si no hay.
func loginBanner(ctx context.Context) *ui.Banner {
	alerts, _ := ctx.Value(ctxLoginAlerts{}).([]auth.LoginAlert)
	if len(alerts) == 0 {
		return nil
	}
	a := alerts[0]
	text := "Se entró a tu cuenta desde un dispositivo nuevo: " + a.Device + ", " + ui.Rel(a.Created) + "."
	if len(alerts) > 1 {
		text = strconv.Itoa(len(alerts)) + " accesos nuevos a tu cuenta; el último desde " + a.Device + ", " + ui.Rel(a.Created) + "."
	}
	return &ui.Banner{Kind: "aviso", Text: text + " ¿Fuiste tú?", Href: "/ajustes/sesiones", Link: "Revisar sesiones"}
}

// sessionIPs dice desde qué direcciones se usó una sesión, con lo que haya: la de entrada, la última o ninguna.
func sessionIPs(first, last string) string {
	switch {
	case first == "" && last == "":
		return ""
	case first == "":
		return "Último uso desde la IP " + last
	case last == "" || last == first:
		return "IP " + first
	}
	return "Entró desde la IP " + first + " · último uso desde " + last
}
