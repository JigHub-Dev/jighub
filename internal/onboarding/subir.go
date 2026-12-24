package onboarding

import (
	"regexp"
	"strings"

	"jighub/internal/terminalid"
)

// PushSteps son las órdenes que suben un proyecto de jig, con su historia, al proyecto vacío jigdProject: primero el ensayo y
// después la subida. `remote` es la dirección de jigd.
func PushSteps(remote, jigdProject string) []Step {
	return []Step{
		{Title: "Mira qué va a subir", Command: pushCommand(remote, jigdProject, "--dry-run"),
			Note: "Desde tu proyecto de jig. ¿Tu carpeta no usa ningún control de versiones? Antes, dentro de ella: jig init --project " +
				ShellWord(jigdProject) + ". No sube nada: da un informe y su id. Se sube todo: los archivos de claves (.env y parecidos) pueden entrar, solo se quedan fuera los que frenen las reglas [scan] del proyecto."},
		{Title: "Súbelo", Command: pushCommand(remote, jigdProject, "--confirm", "ID"),
			Note: "Cambia ID por el del informe. Para subir cambios nuevos, la misma orden sin --confirm. El proyecto de jighub queda enlazado: " +
				"solo recibe lo que subas así. Si contesta que el token no tiene el alcance, ejecuta jig login otra vez."},
	}
}

func pushCommand(remote, jigdProject string, opciones ...string) string {
	return "jig " + strings.Join(terminalid.JigPush(ShellWord(remote), ShellWord(jigdProject), opciones...), " ")
}

// UploadStep es, para quien viene de Git, la orden que sube el repositorio de la carpeta donde se ejecuta al proyecto
// jigdProject. `remote` es la dirección de jigd.
func UploadStep(remote, jigdProject string) Step {
	return Step{Title: "Sube tu repositorio",
		Command: "jig --server " + ShellWord(remote) + " git upload . --project " + ShellWord(jigdProject),
		Note: "Ejecútala dentro de la carpeta de tu repositorio. Sube la rama en la que estás; para otra, añade --branch nombre. " +
			"Los archivos de claves (.env y parecidos) de tu historia pueden entrar, y esta orden no los nombra: solo se quedan fuera los que frenen las reglas [scan] del proyecto. " +
			"Si acabas de crear el proyecto y contesta que el token no tiene el alcance, ejecuta jig login otra vez."}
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
