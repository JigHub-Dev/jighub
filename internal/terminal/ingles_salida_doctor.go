package terminal

// Frases de «jh doctor» que salían en español a quien lo corre en inglés.
func init() {
	enIngles([][2]string{
		{"You haven’t signed in to any jighub with ", "No has entrado en ningún jighub con "},
		{"The clock of this machine is %d s off from the server’s", "El reloj de esta máquina va %d s descuadrado del servidor"},
		{" is for another name (", " es de otro nombre ("},
		{"), not for ", "), no de "},
		{" Your jighub doesn’t hand out jig: it is at https://github.com/jighub-dev/jig (or ask whoever administers the installation).", " Tu jighub no reparte jig: está en https://github.com/jighub-dev/jig (o pídelo a quien administra la instalación)."},
		{" Install it from your jighub: curl -fsSL <address of your jighub>/install.sh | sh", " Se instala desde tu jighub: curl -fsSL <dirección de tu jighub>/install.sh | sh"},
		{": without it “jig clone” fails (jig starts it on your machine).", ": sin él «jig clone» falla (jig lo arranca en tu máquina)."},
		{"JIG_JIGD points to ", "JIG_JIGD apunta a "},
		{"%d MiB left", "quedan %d MiB"},
		{"You can create projects in: ", "Puedes crear proyectos en: "},
		{"/orgs or ask to be invited.", "/orgs o pide que te inviten."},
		{"You can’t write (land changes) in ", "No puedes escribir (entrar cambios) en "},
		{"Free", "Gratis"}, // nombre del plan que manda el servidor
		{"created now", "creado ahora"},
		{"Uploading: %s objects, %.1f MB sent", "Subiendo: %s objetos, %.1f MB enviados"},
		{" of %d", " de %d"},
		{"%s: still %s (%s)…", "%s: sigue %s (%s)…"},
		{"downloading", "bajando"},
		{"proyecto editar %s --descripcion \"what it is, in one sentence\"", "proyecto editar %s --descripcion \"qué es, en una frase\""},
		{"proyecto presentacion %s --temas topic1,topic2", "proyecto presentacion %s --temas tema1,tema2"},
		{"%s answers.", "%s contesta."},
		{"the project declares no check in its jig.toml.", "el proyecto no declara ningún check en su jig.toml."},
		{"this installation’s server doesn’t run code.", "el servidor de esta instalación no ejecuta código."},
		{"running on the server is turned off for this project.", "la ejecución en el servidor está apagada para este proyecto."},
		{"days", "días"},
		{"hours", "horas"},
		{"maintainers and owners", "mantenedores y dueños"},
		{"only the owners", "solo los dueños"},
		{"Project ", "El proyecto "},
	})
}
