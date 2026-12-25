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
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// «Traer un repositorio que tienes en tu computadora»: `jig push` contra un proyecto recién creado y, plegado para quien viene
// de Git, `jig git upload` (jig @299). jig solo admite
// una historia entera con el tronco en @1 y sin archivos: con un README, un jig.toml o una licencia contesta non_fast_forward.

// repoUploadOf decide si a quien mira se le ofrece subir un repositorio a este proyecto. Solo con jig abierto por red, con el
// proyecto sin nada y a quien puede entrar cambios en él ahora mismo. Falla si no se pudo saber si el proyecto está vacío.
func (s *Server) repoUploadOf(ctx context.Context, ref vbase.ProjectRef, u *store.User, tip uint64) (vcodigo.RepoUpload, error) {
	remote, p := s.cfg.JigdRemoteURL(), ref.Project
	if remote == "" || u == nil || ref.Trunk != "" || tip != 1 || !s.can(ctx, u, authz.ProjectLand, ref) {
		return vcodigo.RepoUpload{}, nil
	}
	if entries, err := s.treeMemo(ctx, p, tip, ""); err != nil || len(entries) > 0 {
		return vcodigo.RepoUpload{}, err
	}
	const no = "Ahora no se puede subir un repositorio a este proyecto: "
	switch {
	case p.ArchivedAt.Valid:
		return vcodigo.RepoUpload{Blocked: no + "está archivado."}, nil
	case vbase.CodeClosed(ctx) || p.JigdDoubtMs != nil:
		return vcodigo.RepoUpload{Blocked: no + "no admite cambios desde tu cuenta."}, nil
	case s.reviewHeld(ctx, ref):
		return vcodigo.RepoUpload{Blocked: no + "exige revisión, y una subida de historia entra sin ella."}, nil
	}
	if v := s.exch.PuedeEntrar(ctx, actorOf(u), p); v != nil {
		return vcodigo.RepoUpload{Blocked: no + v.Motivo}, nil
	}
	// Instalar va primero: quien llega sube antes de leer «Trabajar con jig», y sin jig `jig login` no existe.
	steps := onboarding.RemoteSteps(s.cfg.BaseURL, remote, "", "")
	topes := s.gitUploadTopes(ctx)
	upload := onboarding.UploadStep(remote, p.JigdProject) // lo de quien viene de Git

	if jhDir() != "" { // donde se reparte jh, lo mismo es una orden que además prueba antes que todo cabe
		site := strings.TrimRight(s.cfg.BaseURL, "/")
		upload.Note += " También con jh, desde esa carpeta: " + onboarding.JHUpload(ref.Org.Slug, p.Slug, p.Visibility) +
			" (antes, una vez: curl -fsSL " + site + "/jh/install.sh | sh y " + terminalid.Nombre + " entrar " + site + ")."
	}
	if migrate.Offered() { // con git solo sube el código: lo demás se dice aquí o no se descubre
		upload.Note += " Cuando esté arriba, sus issues, versiones y pull requests cerrados se traen desde /migrar/github (o /migrar/gitlab, /migrar/gitea y, solo los pull requests, /migrar/bitbucket)."
	}
	return vcodigo.RepoUpload{Steps: append(steps, onboarding.PushSteps(remote, p.JigdProject)...), Git: []onboarding.Step{upload},
		Caps: uploadCaps(topes), Troubles: uploadTroubles(topes)}, nil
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

// helpUpload son las órdenes de la ayuda (ayuda/traer-repositorio.md) para un proyecto de jig, y helpGitUpload la de quien
// viene de Git, con un nombre de proyecto de ejemplo.
func helpUpload(site, remote string) string {
	if remote == "" {
		return ""
	}
	push := onboarding.PushSteps(remote, helpProject)
	return helpBlock(append(onboarding.RemoteSteps(site, remote, "", ""), push[0])) +
		"\n\nEl informe da un id. Con él, súbelo:\n\n" + helpBlock(push[1:])
}

func helpGitUpload(remote string) string {
	if remote == "" {
		return ""
	}
	return helpBlock([]onboarding.Step{onboarding.UploadStep(remote, helpProject)})
}

const helpProject = "mi-organizacion.mi-proyecto"

func helpBlock(steps []onboarding.Step) string {
	out := "```sh\n"
	for _, st := range steps {
		out += st.Command + "\n"
	}
	return out + "```"
}
