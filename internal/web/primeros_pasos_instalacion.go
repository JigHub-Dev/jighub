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
	"jighub/internal/store"
)

// Primeros pasos de una instalación nueva (`/admin/primeros-pasos`): qué falta por configurar, calculado de la configuración y
// de los datos. Solo para quien la administra. No llama a ningún servicio de fuera (a jigd, el motor propio, solo le hace ping)
// y de las variables de entorno enseña el nombre, nunca el valor.

// installCookie recuerda en este navegador que no se quiere el aviso del panel.
const installCookie = "jighub_admin_pasos"

// InstallStep es una cosa que configurar.
type InstallStep struct {
	Key    string
	Title  string
	Body   string // qué pasa si falta
	Check  string // qué dato lo marca como hecho
	Done   bool
	Vars   []string // variables de entorno donde se arregla: solo el nombre
	Action string   // texto del enlace, si se arregla en una página
	Href   string
}

// InstallStepsVM es la página.
type InstallStepsVM struct {
	Page
	Steps  []InstallStep
	Done   int
	Hidden bool // el aviso del panel está oculto en este navegador
}

// InstallNotice es el aviso del panel: los títulos de lo que falta.
type InstallNotice struct{ Pending []string }

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.api.SetSetupSteps(s.setupStepsAPI) // /api/v1/instance/setup
		g.HandleFunc("GET /admin/primeros-pasos", s.adminOnly(s.adminInstallSteps))
		g.HandleFunc("POST /admin/primeros-pasos", s.adminOnly(s.adminInstallStepsNotice))
	})
}

// installSteps arma la lista. En la nube no salen la dirección con TLS (sin ella no arranca), el primer proyecto ni las
// invitaciones (los proyectos y los equipos son de cada cliente).
func (s *Server) installSteps(ctx context.Context, u store.User, projects, persons int, engineOK bool) []InstallStep {
	cloud := s.cfg.Mode == config.ModeCloud
	var steps []InstallStep
	if !cloud {
		steps = append(steps, InstallStep{Key: "direccion", Title: "Dirección pública con TLS",
			Body:  "Sin una dirección https que otras máquinas alcancen, las cookies pueden viajar sin cifrar y los enlaces de los avisos no sirven fuera de este equipo. Las passkeys quedan atadas a la dirección: conviene fijarla antes de registrar ninguna.",
			Check: "Se marca cuando la dirección es https, no apunta a esta máquina y el modo de desarrollo está apagado.",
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
	backup, backupBody := false, "jighub no sabe si hay respaldos, porque no tiene dónde leer la marca del último. Si se daña el disco, se pierde todo lo que no esté copiado."
	if dir := strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR")); dir != "" {
		backup = estadoRespaldo(dir, time.Now()) == "ok"
		backupBody = "No consta un respaldo terminado bien en las últimas 26 horas. Si se daña el disco, se pierde todo lo posterior al último que haya."
	}
	steps = append(steps,
		InstallStep{Key: "acceso", Title: "Passkey o segundo factor en tu cuenta",
			Body:  "Tu cuenta puede cambiar toda la instalación y todavía no tiene ninguno de los dos.",
			Check: "Se marca cuando tu cuenta tiene una passkey o la verificación en dos pasos.",
			Done:  secured, Action: "Ir a Seguridad", Href: "/ajustes/seguridad"},
		InstallStep{Key: "correo", Title: "Correo saliente",
			Body:  "No sale ningún correo: los avisos solo se ven en la web y nadie puede crear ni recuperar su cuenta con un código por correo.",
			Check: "Se marca cuando jighub arrancó con un servidor de correo y un remitente.",
			Done:  s.vivo.mail, Vars: []string{"JIGHUB_SMTP_ADDR", "JIGHUB_SMTP_FROM"}},
		InstallStep{Key: "respaldos", Title: "Respaldos", Body: backupBody,
			Check: "Se marca cuando hay un respaldo terminado bien en las últimas 26 horas.",
			Done:  backup, Vars: []string{"JIGHUB_BACKUP_STATUS_DIR"}, Action: "Ver respaldos", Href: "/admin/respaldos"},
		InstallStep{Key: "motor", Title: "Conexión con jigd",
			Body:  "jigd guarda el código. Sin él no se puede ver, crear ni importar proyectos.",
			Check: "Se marca cuando jigd responde al abrir esta página.",
			Done:  engineOK, Vars: []string{engineVar}},
	)
	if !cloud {
		steps = append(steps,
			InstallStep{Key: "proyecto", Title: "Primer proyecto",
				Body:  "La instalación no tiene ningún proyecto: no hay código que ver ni tronco donde entrar cambios.",
				Check: "Se marca cuando hay al menos un proyecto.",
				Done:  projects > 0, Action: "Crear un proyecto", Href: "/nuevo"},
			InstallStep{Key: "invitaciones", Title: "Invitar a alguien más",
				Body:  "Solo hay una cuenta de persona: nadie más puede revisar, ni entrar si tú no puedes.",
				Check: "Se marca cuando hay una segunda persona con cuenta; una invitación sin aceptar no basta.",
				Done:  persons > 1, Action: "Invitar", Href: "/orgs/" + s.org.Slug + "/miembros"},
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
	for _, st := range s.installSteps(ctx, store.User{ID: actor.ID}, ov.Projects, ov.Persons, engineOK) {
		x := api.SetupStep{Key: st.Key, Title: st.Title, Done: st.Done, Body: st.Body, Check: st.Check, Variables: []string{}, Path: st.Href}
		x.Variables = append(x.Variables, st.Vars...)
		out = append(out, x)
	}
	return out, nil
}

// installNotice es el aviso del panel, o nil si no falta nada o se ocultó en este navegador.
func installNotice(r *http.Request, steps []InstallStep) *InstallNotice {
	if installHidden(r) {
		return nil
	}
	n := &InstallNotice{}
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
	vm := InstallStepsVM{Page: s.adminPage(w, r, u, "Primeros pasos", "Primeros pasos"),
		Steps: s.installSteps(r.Context(), u, ov.Projects, ov.Persons, engineOK), Hidden: installHidden(r)}
	for _, st := range vm.Steps {
		if st.Done {
			vm.Done++
		}
	}
	s.render(w, r, http.StatusOK, installStepsPage(vm))
}

// adminInstallStepsNotice oculta o vuelve a mostrar el aviso del panel en este navegador.
func (s *Server) adminInstallStepsNotice(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	cookie := &http.Cookie{Name: installCookie, Value: "1", Path: "/admin", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()}
	msg := "Aviso oculto en este navegador. La lista sigue en la pestaña Primeros pasos."
	if r.PostFormValue("aviso") == "mostrar" {
		cookie.Value, cookie.MaxAge = "", -1
		msg = "El aviso vuelve a salir en el panel mientras falte algo."
	}
	http.SetCookie(w, cookie)
	to := "/admin/primeros-pasos"
	if r.PostFormValue("volver") == "/admin" {
		to = "/admin"
	}
	s.finish(w, r, to, nil, msg)
}
