package web

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcomunidad"
)

// Primeros pasos de una instalación nueva (`/admin/primeros-pasos`): qué falta por configurar, calculado de la configuración y
// de los datos. Solo para quien la administra. No llama a ningún servicio de fuera (a jigd, el motor propio, solo le hace ping)
// y de las variables de entorno enseña el nombre, nunca el valor.

// installCookie recuerda en este navegador que no se quiere el aviso del panel.
const installCookie = "jighub_admin_pasos"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.api.SetSetupSteps(s.setupStepsAPI) // /api/v1/instance/setup
		g.HandleFunc("GET /admin/primeros-pasos", s.adminOnly(s.adminInstallSteps))
		g.HandleFunc("POST /admin/primeros-pasos", s.adminOnly(s.adminInstallStepsNotice))
	})
}

// installSteps arma la lista. En la nube no salen la dirección con TLS (sin ella no arranca), el primer proyecto ni las
// invitaciones (los proyectos y los equipos son de cada cliente).
func (s *Server) installSteps(ctx context.Context, u store.User, projects, persons int, engineOK bool) []vcomunidad.InstallStep {
	cloud := s.cfg.Mode == config.ModeCloud
	var steps []vcomunidad.InstallStep
	if !cloud {
		steps = append(steps, vcomunidad.InstallStep{Key: "direccion", Title: textos.ComunidadPortalInstalarDirTitulo.T(ctx),
			Body:  textos.ComunidadPortalInstalarDirCuerpo.T(ctx),
			Check: textos.ComunidadPortalInstalarDirMarca.T(ctx),
			Done:  s.cfg.PublicTLS(), Vars: []string{"JIGHUB_BASE_URL", "JIGHUB_DEV"}})
	}
	passkeys, err := s.q.CountPasskeys(ctx, u.ID)
	secured := err == nil && passkeys > 0
	if !secured {
		totp, err := s.q.HasConfirmedTOTP(ctx, u.ID)
		secured = err == nil && totp
	}
	engineVar := "JIGHUB_JIGD_SOCKET"
	if s.cfg.JigdURL != "" {
		engineVar = "JIGHUB_JIGD_URL"
	}
	backup, backupBody := false, textos.ComunidadPortalInstalarSinMarcaRespaldo.T(ctx)
	if dir := strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR")); dir != "" {
		backup = estadoRespaldo(dir, time.Now()) == "ok"
		backupBody = textos.ComunidadPortalInstalarSinRespaldoReciente.T(ctx)
	}
	steps = append(steps,
		vcomunidad.InstallStep{Key: "acceso", Title: textos.ComunidadPortalInstalarAccesoTitulo.T(ctx),
			Body:  textos.ComunidadPortalInstalarAccesoCuerpo.T(ctx),
			Check: textos.ComunidadPortalInstalarAccesoMarca.T(ctx),
			Done:  secured, Action: textos.ComunidadPortalInstalarAccesoAccion.T(ctx), Href: "/ajustes/seguridad"},
		vcomunidad.InstallStep{Key: "correo", Title: textos.ComunidadPortalInstalarCorreoTitulo.T(ctx),
			Body:  textos.ComunidadPortalInstalarCorreoCuerpo.T(ctx),
			Check: textos.ComunidadPortalInstalarCorreoMarca.T(ctx),
			Done:  s.vivo.Mail, Vars: []string{"JIGHUB_SMTP_ADDR", "JIGHUB_SMTP_FROM"}},
		vcomunidad.InstallStep{Key: "respaldos", Title: textos.ComunidadPortalInstalarRespaldosTitulo.T(ctx), Body: backupBody,
			Check: textos.ComunidadPortalInstalarRespaldosMarca.T(ctx),
			Done:  backup, Vars: []string{"JIGHUB_BACKUP_STATUS_DIR"}, Action: textos.ComunidadPortalInstalarRespaldosAccion.T(ctx), Href: "/admin/respaldos"},
		vcomunidad.InstallStep{Key: "motor", Title: textos.ComunidadPortalInstalarMotorTitulo.T(ctx),
			Body:  textos.ComunidadPortalInstalarMotorCuerpo.T(ctx),
			Check: textos.ComunidadPortalInstalarMotorMarca.T(ctx),
			Done:  engineOK, Vars: []string{engineVar}},
	)
	if !cloud {
		steps = append(steps,
			vcomunidad.InstallStep{Key: "proyecto", Title: textos.ComunidadPortalInstalarProyectoTitulo.T(ctx),
				Body:  textos.ComunidadPortalInstalarProyectoCuerpo.T(ctx),
				Check: textos.ComunidadPortalInstalarProyectoMarca.T(ctx),
				Done:  projects > 0, Action: textos.ComunidadPortalInstalarProyectoAccion.T(ctx), Href: "/nuevo"},
			vcomunidad.InstallStep{Key: "invitaciones", Title: textos.ComunidadPortalInstalarInvitarTitulo.T(ctx),
				Body:  textos.ComunidadPortalInstalarInvitarCuerpo.T(ctx),
				Check: textos.ComunidadPortalInstalarInvitarMarca.T(ctx),
				Done:  persons > 1, Action: textos.ComunidadPortalInstalarInvitarAccion.T(ctx), Href: "/orgs/" + s.org.Slug + "/miembros"},
		)
	}
	return steps
}

// setupStepsAPI es la misma lista para la API, que ya comprobó que quien pide administra la instalación.
func (s *Server) setupStepsAPI(ctx context.Context, actor authz.Actor) ([]api.SetupStep, error) {
	actor.Token = nil // accounts no deja administrar con token; la API ya miró el suyo
	ov, err := s.accounts.AdminOverview(ctx, accounts.Caller{Actor: actor})
	if err != nil {
		return nil, err
	}
	_, _, engineOK, _ := s.pingBackends(ctx)
	var out []api.SetupStep
	for _, st := range s.installSteps(idioma.Con(ctx, string(idioma.ES)), store.User{ID: actor.ID}, ov.Projects, ov.Persons, engineOK) {
		x := api.SetupStep{Key: st.Key, Title: st.Title, Done: st.Done, Body: st.Body, Check: st.Check, Variables: []string{}, Path: st.Href}
		x.Variables = append(x.Variables, st.Vars...)
		out = append(out, x)
	}
	return out, nil
}

// installNotice es el aviso del panel, o nil si no falta nada o se ocultó en este navegador.
func installNotice(r *http.Request, steps []vcomunidad.InstallStep) *vcomunidad.InstallNotice {
	if installHidden(r) {
		return nil
	}
	n := &vcomunidad.InstallNotice{}
	for _, st := range steps {
		if !st.Done {
			n.Pending = append(n.Pending, st.Title)
		}
	}
	if len(n.Pending) == 0 {
		return nil
	}
	return n
}

func installHidden(r *http.Request) bool {
	c, err := r.Cookie(installCookie)
	return err == nil && c.Value != ""
}

func (s *Server) adminInstallSteps(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ov, err := s.accounts.AdminOverview(r.Context(), c)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	_, _, engineOK, _ := s.pingBackends(r.Context())
	vm := vcomunidad.InstallStepsVM{Page: s.adminPage(w, r, u, textos.ComunidadPortalInstalarTitulo.T(r.Context()), textos.ComunidadPortalInstalarTitulo.T(r.Context())),
		Steps: s.installSteps(r.Context(), u, ov.Projects, ov.Persons, engineOK), Hidden: installHidden(r)}
	for _, st := range vm.Steps {
		if st.Done {
			vm.Done++
		}
	}
	s.render(w, r, http.StatusOK, vcomunidad.InstallStepsPage(vm))
}

// adminInstallStepsNotice oculta o vuelve a mostrar el aviso del panel en este navegador.
func (s *Server) adminInstallStepsNotice(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	cookie := &http.Cookie{Name: installCookie, Value: "1", Path: "/admin", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()}
	msg := textos.ComunidadPortalInstalarOculto.T(r.Context())
	if r.PostFormValue("aviso") == "mostrar" {
		cookie.Value, cookie.MaxAge = "", -1
		msg = textos.ComunidadPortalInstalarVuelve.T(r.Context())
	}
	http.SetCookie(w, cookie)
	to := "/admin/primeros-pasos"
	if r.PostFormValue("volver") == "/admin" {
		to = "/admin"
	}
	s.finish(w, r, to, nil, msg)
}
