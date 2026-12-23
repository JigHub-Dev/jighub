package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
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
	Owned    auth.Owned
	Devices  []DeviceGroup // máquinas, aplicaciones y tokens (aparatos.go)
}

func (s *Server) sessionsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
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
	if vm.Owned, err = s.auth.Revocable(ctx, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus tokens y máquinas", err.Error())
		return
	}
	if vm.Devices, err = s.deviceGroups(ctx, s.devicesViewer(r, c)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus máquinas y tokens", err.Error())
		return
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
	if !s.formOrFail(w, r) {
		return
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/sesiones", nil)
}

// secureAccount es «Asegurar la cuenta» de Ajustes → Seguridad: lo de cerrar las demás sesiones y, si se elige, quitar una passkey.
func (s *Server) secureAccount(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	var passkey []byte
	if v := formVal(r, "passkey"); v != "" {
		raw, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			s.notFound(w, r)
			return
		}
		passkey = raw
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/seguridad", passkey)
}

func (s *Server) secureAccountAndReport(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, back string, passkey []byte) {
	revoke := formVal(r, "revocar") != ""
	res, err := s.auth.SecureAccount(r.Context(), u.ID, auth.Securing{Current: sessionToken(r), IP: c.IP, Revoke: revoke, Passkey: passkey})
	if err == nil {
		s.accounts.NotifyRevokedRunners(r.Context(), res.Gone, "revocado en jighub por su dueña")
	}
	s.finish(w, r, back, err, securedText(res, revoke, passkey != nil))
}

// securedText dice qué se cortó.
func securedText(res auth.Secured, revoke, passkey bool) string {
	var parts []string
	if passkey {
		parts = append(parts, "Passkey quitada.")
	}
	switch {
	case res.Sessions == 0:
		parts = append(parts, "No había otras sesiones abiertas.")
	case res.Sessions == 1:
		parts = append(parts, "Se cerró 1 sesión.")
	default:
		parts = append(parts, "Se cerraron "+strconv.FormatInt(res.Sessions, 10)+" sesiones.")
	}
	switch {
	case !revoke:
	case res.Total() == 0:
		parts = append(parts, "No había tokens, máquinas ni aplicaciones que revocar.")
	default:
		parts = append(parts, "Revocado: "+ownedText(res.Owned)+".")
	}
	return strings.Join(parts, " ")
}

// ownedText enumera tokens, máquinas, ejecutores y aplicaciones.
func ownedText(o auth.Owned) string {
	return plural(int(o.Tokens), "token", "tokens") + ", " +
		plural(int(o.Machines), "máquina conectada", "máquinas conectadas") + ", " +
		plural(int(o.Runners), "ejecutor", "ejecutores") + " y " +
		plural(int(o.Apps), "aplicación autorizada", "aplicaciones autorizadas")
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
