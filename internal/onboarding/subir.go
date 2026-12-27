package onboarding

import (
	"context"
	"regexp"
	"strings"

	"jighub/internal/terminalid"
	"jighub/internal/textos"
)

// PushSteps son las órdenes que suben un proyecto de jig, con su historia, al proyecto vacío jigdProject: primero el ensayo y
// después la subida. `remote` es la dirección de jigd.
func PushSteps(remote, jigdProject string) []Step {
	return []Step{
		SaidStep(pushCommand(remote, jigdProject, "--dry-run"), textos.EntregaFPasoMiraSubir.T,
			func(ctx context.Context) string { return textos.EntregaFNotaMiraSubir.T(ctx, ShellWord(jigdProject)) }),
		SaidStep(pushCommand(remote, jigdProject, "--confirm", "ID"), textos.EntregaFPasoSubelo.T, textos.EntregaFNotaSubelo.T),
	}
}

func pushCommand(remote, jigdProject string, opciones ...string) string {
	return "jig " + strings.Join(terminalid.JigPush(ShellWord(remote), ShellWord(jigdProject), opciones...), " ")
}

// UploadStep es, para quien viene de Git, la orden que sube el repositorio de la carpeta donde se ejecuta al proyecto
// jigdProject. `remote` es la dirección de jigd.
func UploadStep(remote, jigdProject string) Step {
	return SaidStep("jig --server "+ShellWord(remote)+" git upload . --project "+ShellWord(jigdProject), textos.EntregaFPasoSubeRepo.T, textos.EntregaFNotaSubeRepo.T)
}

// reShellWord es lo que una consola toma tal cual como una sola palabra.
var reShellWord = regexp.MustCompile(`^[A-Za-z0-9_./:][A-Za-z0-9_./:-]*$`)

// ShellWord deja v listo para pegarlo en una terminal: entre comillas solo si hace falta.
func ShellWord(v string) string {
	if reShellWord.MatchString(v) {
		return v
	}
	return shellQuote(v)
}
