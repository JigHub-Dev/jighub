package web

import (
	"context"
	"regexp"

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
