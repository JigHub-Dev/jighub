package web

// «Máquinas, aplicaciones y tokens» en Ajustes → Sesiones (internal/aparatos): en la misma página que las sesiones del
// navegador, lo demás que puede actuar con la cuenta sin volver a entrar, propio y de los agentes a cargo. Cerrar no pide
// «confirma que eres tú», como las demás formas de cerrar.

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /ajustes/sesiones/aparatos/{kind}/{id}/cerrar", s.acct(s.deviceClose))
		g.HandleFunc("POST /ajustes/sesiones/aparatos/cerrar-cuenta", s.acct(s.deviceCloseAccount))
	})
}

// expiredLast ordena las sesiones caducadas al final, sin tocar el orden de las demás.
func expiredLast(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

func (s *Server) devicesViewer(r *http.Request, c accounts.Caller) aparatos.Viewer {
	v := aparatos.Viewer{Actor: c.Actor, IP: c.IP}
	if tok := sessionToken(r); tok != "" {
		v.SessionHash = auth.SessionHash(tok)
	}
	return v
}

// deviceGroups agrupa por cuenta lo que no está ya en la lista de sesiones propias del navegador.
func (s *Server) deviceGroups(ctx context.Context, v aparatos.Viewer) ([]vcuentas.DeviceGroup, error) {
	items, err := aparatos.New(s.pool, s.authz).List(ctx, v)
	if errors.Is(err, aparatos.ErrForbidden) { // una cuenta que ya no puede mirarlo se queda con sus sesiones
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []vcuentas.DeviceGroup
	for _, x := range items {
		own := x.Account == v.Actor.ID
		if own && x.Kind == aparatos.Web {
			continue
		}
		if len(out) == 0 || out[len(out)-1].Handle != x.Handle {
			out = append(out, vcuentas.DeviceGroup{Handle: x.Handle, Own: own, Managed: x.Managed && x.Agent})
		}
		out[len(out)-1].Items = append(out[len(out)-1].Items, x)
	}
	return out, nil
}

func (s *Server) deviceClose(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.finish(w, r, "/ajustes/sesiones", aparatos.ErrNotFound, "")
		return
	}
	current, err := aparatos.New(s.pool, s.authz).Close(r.Context(), s.devicesViewer(r, c), aparatos.Kind(r.PathValue("kind")), id)
	if err == nil && current { // cerrar la propia sesión es salir
		s.auth.SetCookie(w, auth.CookieName, "", -1)
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	s.finish(w, r, "/ajustes/sesiones", err, textos.CuentasConectarCerrada.T(r.Context()))
}

func (s *Server) deviceCloseAccount(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	handle := formVal(r, "cuenta")
	if handle == "" {
		s.finish(w, r, "/ajustes/sesiones", aparatos.ErrNotFound, "")
		return
	}
	n, err := aparatos.New(s.pool, s.authz).CloseAll(r.Context(), s.devicesViewer(r, c), handle)
	s.finish(w, r, "/ajustes/sesiones", err, textos.CuentasConectarCerradoLoDe.T(r.Context(), handle, textos.CuentasConectarAccesos.T(r.Context(), n)))
}
