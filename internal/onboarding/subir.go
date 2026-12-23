package onboarding

import "regexp"

// UploadStep es la orden que sube el repositorio de la carpeta donde se ejecuta al proyecto jigdProject. `remote` es la
// dirección de jigd.
func UploadStep(remote, jigdProject string) Step {
	return Step{Title: "Sube tu repositorio",
		Command: "jig --server " + ShellWord(remote) + " git upload . --project " + ShellWord(jigdProject),
		Note: "Ejecútala dentro de la carpeta de tu repositorio. Sube la rama en la que estás; para otra, añade --branch nombre. " +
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
