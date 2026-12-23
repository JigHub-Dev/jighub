package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/terminalid"
)

// «Traer un repositorio que tienes en tu computadora»: `jig git upload` (jig @299) contra un proyecto recién creado. jig solo admite
// una historia entera con el tronco en @1 y sin archivos: con un README, un jig.toml o una licencia contesta non_fast_forward.

// repoUpload es ese apartado de los primeros pasos. Sin Steps no se ofrece; Blocked dice por qué a quien venía a subir.
type repoUpload struct {
	Steps    []onboarding.Step
	Caps     string          // los topes (uploadCaps)
	Troubles []uploadTrouble // lo que puede salir mal y cómo se arregla
	Blocked  string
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
	topes := s.gitUploadTopes(ctx)
	upload := onboarding.UploadStep(remote, p.JigdProject)
	if jhDir() != "" { // donde se reparte jh, lo mismo es una orden que además prueba antes que todo cabe
		site := strings.TrimRight(s.cfg.BaseURL, "/")
		upload.Note += " También con jh, desde esa carpeta: " + terminalid.Nombre + " subir . --dueno " + onboarding.ShellWord(ref.Org.Slug) +
			" --nombre " + onboarding.ShellWord(p.Slug) + " (antes, una vez: curl -fsSL " + site + "/jh/install.sh | sh y " + terminalid.Nombre + " entrar " + site + ")."
	}
	if migrate.Offered() { // con git solo sube el código: lo demás se dice aquí o no se descubre
		upload.Note += " Cuando esté arriba, sus issues, versiones y pull requests cerrados se traen desde /migrar/github (o /migrar/gitlab, /migrar/gitea y, solo los pull requests, /migrar/bitbucket)."
	}
	return repoUpload{Steps: append(steps, upload), Caps: uploadCaps(topes), Troubles: uploadTroubles(topes)}
}

// reCloneAddress es lo único que entra en la orden `git clone`: https sin usuario, «?» ni «#», y sin nada que una consola
// interprete. Lo que onboarding.ShellWord no toma tal cual («~», «+», «%20») va entre comillas.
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
	return onboarding.Step{Title: "Clona tu repositorio", Command: "git clone " + onboarding.ShellWord(string(v)),
		Note: "Si ya tienes la carpeta, sáltalo. Antes de «Sube tu repositorio», entra con cd en la carpeta del repositorio."}, true
}

// helpUpload son las órdenes de la ayuda (ayuda/traer-repositorio.md), con un nombre de proyecto de ejemplo.
func helpUpload(site, remote string) string {
	if remote == "" {
		return ""
	}
	steps := append(onboarding.RemoteSteps(site, remote, "", ""), onboarding.UploadStep(remote, "mi-organizacion.mi-proyecto"))
	out := "```sh\n"
	for _, st := range steps {
		out += st.Command + "\n"
	}
	return out + "```"
}
