package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"regexp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// «Traer un repositorio que tienes en tu computadora»: `jig git upload` (jig @299) contra un proyecto recién creado. jig solo admite
// una historia entera con el tronco en @1 y sin archivos: con un README, un jig.toml o una licencia contesta non_fast_forward.

// repoUpload es ese apartado de los primeros pasos. Sin Steps no se ofrece; Blocked dice por qué a quien venía a subir.
type repoUpload struct {
	Steps   []onboarding.Step
	Blocked string
}

// repoUploadOf decide si a quien mira se le ofrece subir un repositorio a este proyecto. Solo con jig abierto por red, con el
// proyecto sin nada y a quien puede entrar cambios en él ahora mismo.
func (s *Server) repoUploadOf(ctx context.Context, ref ProjectRef, u *store.User, tip uint64) repoUpload {
	remote, p := s.cfg.JigdRemoteURL(), ref.Project
	if remote == "" || u == nil || ref.Trunk != "" || tip != 1 || !s.can(ctx, u, authz.ProjectLand, ref) {
		return repoUpload{}
	}
	if entries, err := s.treeMemo(ctx, p, tip, ""); err != nil || len(entries) > 0 {
		return repoUpload{}
	}
	const no = "Ahora no se puede subir un repositorio a este proyecto: "
	switch {
	case p.ArchivedAt.Valid:
		return repoUpload{Blocked: no + "está archivado."}
	case codeClosed(ctx) || p.JigdDoubtMs != nil:
		return repoUpload{Blocked: no + "no admite cambios desde tu cuenta."}
	case s.reviewHeld(ctx, ref):
		return repoUpload{Blocked: no + "exige revisión, y una subida de historia entra sin ella."}
	}
	if v := s.exch.PuedeEntrar(ctx, actorOf(u), p); v != nil {
		return repoUpload{Blocked: no + v.Motivo}
	}
	// En una instalación propia no se promete /install.sh: no la sirven todas.
	steps := onboarding.RemoteSteps(s.cfg.BaseURL, remote, "", "")
	if s.jigFolders() {
		steps = steps[2:]
	}
	return repoUpload{Steps: append(steps, repoUploadStep(remote, p.JigdProject))}
}

// repoUploadStep es la orden que sube el repositorio de la carpeta donde se ejecuta.
func repoUploadStep(remote, jigdProject string) onboarding.Step {
	return onboarding.Step{Title: "Sube tu repositorio",
		Command: "jig --server " + shellWord(remote) + " git upload . --project " + shellWord(jigdProject),
		Note: "Ejecútala dentro de la carpeta de tu repositorio. Sube la rama en la que estás; para otra, añade --branch nombre. " +
			"Si acabas de crear el proyecto y contesta que el token no tiene el alcance, ejecuta jig login otra vez."}
}

// reShellWord es lo que una consola toma tal cual como una sola palabra.
var reShellWord = regexp.MustCompile(`^[A-Za-z0-9_./:][A-Za-z0-9_./:-]*$`)

// shellWord deja v listo para pegarlo en una terminal: entre comillas solo si hace falta.
func shellWord(v string) string {
	if reShellWord.MatchString(v) {
		return v
	}
	return shellQuote(v)
}

// Con importar apagado y jig abierto por red, /importar no trae nada: crea el proyecto vacío por el camino de siempre y los
// primeros pasos enseñan cómo subirlo. El servidor no se conecta a la dirección que se pegue ni la guarda: solo viaja en una cookie
// de ese navegador hasta esos pasos, para poner delante el `git clone`.
func (s *Server) uploadOnly() bool { return s.onb.GitImportOff && s.cfg.JigdRemoteURL() != "" }

// reCloneAddress es lo único que entra en la orden `git clone`: https sin usuario, «?» ni «#», y sin nada que una consola
// interprete. Lo que shellWord no toma tal cual («~», «+», «%20») va entre comillas.
var reCloneAddress = regexp.MustCompile(`^https://[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?(/([A-Za-z0-9._~+-]|%[0-9A-Fa-f]{2})+)+/?$`)

func validCloneAddress(v string) bool { return len(v) <= 400 && reCloneAddress.MatchString(v) }

// badCloneAddress no repite lo que se pegó: puede llevar una clave.
const badCloneAddress = "La dirección tiene que ser https, sin usuario, clave, «?» ni «#», como https://github.com/organizacion/proyecto. " +
	"No la guardamos ni la repetimos: escríbela otra vez así, o deja el campo vacío."

const cloneCookie = "jighub_clonar"

// setCloneAddress deja la dirección en el navegador, solo para las páginas de ese proyecto. Vacía borra la que hubiera.
func (s *Server) setCloneAddress(w http.ResponseWriter, base, address string) {
	c := &http.Cookie{Name: cloneCookie, Path: base, MaxAge: -1, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode}
	if address != "" {
		c.Value, c.MaxAge = base64.RawURLEncoding.EncodeToString([]byte(address)), 3600
	}
	http.SetCookie(w, c)
}

// cloneStep es el paso de clonar. Lo que trae la cookie se comprueba otra vez: viene del navegador.
func cloneStep(r *http.Request) (onboarding.Step, bool) {
	c, err := r.Cookie(cloneCookie)
	if err != nil {
		return onboarding.Step{}, false
	}
	v, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || !validCloneAddress(string(v)) {
		return onboarding.Step{}, false
	}
	return onboarding.Step{Title: "Clona tu repositorio", Command: "git clone " + shellWord(string(v)),
		Note: "Si ya tienes la carpeta, sáltalo. Antes de «Sube tu repositorio», entra con cd en la carpeta del repositorio."}, true
}

// importEmptyPost es el POST de /importar cuando el servidor no importa.
func (s *Server) importEmptyPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	noStore(w)
	address := formVal(r, "url")
	bad := address != "" && !validCloneAddress(address)
	// La pantalla de confirmación copia el formulario entero: lo que no se puede repetir sale antes. El token solo llega de una
	// página abierta cuando importar estaba encendido.
	r.PostForm.Del("token")
	if bad {
		address = ""
		r.PostForm.Del("url")
	}
	val := map[string]string{"org": formVal(r, "org"), "url": address, "nombre": formVal(r, "nombre"), "visibilidad": formVal(r, "visibilidad")}
	if val["visibilidad"] == "" {
		val["visibilidad"] = authz.VisPrivate
	}
	redo := func(msg string, status int) {
		vm := ImportFormVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Vis: visOptions(val["visibilidad"]), Error: msg, Upload: true}
		vm.Page = s.pageFor(w, r, u, uploadTitle, "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: uploadTitle})
		s.render(w, r, status, importFormPage(vm))
	}
	if bad {
		redo(badCloneAddress, http.StatusUnprocessableEntity)
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, val["org"])
	if err != nil {
		redo("Elige la organización donde se crea el proyecto.", http.StatusUnprocessableEntity)
		return
	}
	if val["visibilidad"] == authz.VisPublic && !s.requireConfirmed(w, r, u) {
		return
	}
	p, err := s.onb.Create(ctx, c, onboarding.NewProject{Org: org, Name: val["nombre"], Visibility: val["visibilidad"],
		Initial: onboarding.Initial{Template: onboarding.TemplateEmpty}}) // jig solo admite una historia en un proyecto sin archivos
	if err != nil {
		msg, status := s.userMessage(err)
		redo(msg, limitStatus(w, r, err, status))
		return
	}
	base := "/" + org.Slug + "/" + p.Slug
	s.setCloneAddress(w, base, address)
	http.Redirect(w, r, base+"/primeros-pasos?nuevo=1&subir=1#traer-repo", http.StatusSeeOther)
}

// helpUpload son las órdenes de la ayuda (ayuda/traer-repositorio.md), con un nombre de proyecto de ejemplo.
func helpUpload(site, remote string) string {
	if remote == "" {
		return ""
	}
	steps := append(onboarding.RemoteSteps(site, remote, "", ""), repoUploadStep(remote, "mi-organizacion.mi-proyecto"))
	out := "```sh\n"
	for _, st := range steps {
		out += st.Command + "\n"
	}
	return out + "```"
}
