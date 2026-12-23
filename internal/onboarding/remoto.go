package onboarding

import "strings"

// RemoteSteps son las órdenes para trabajar desde una máquina que no es la de jigd: instalar jig, `jig login`, `jig clone` y el ciclo
// de siempre sobre la copia (secciones «El cliente jig por red» y «Descubrimiento de proyecto» del protocolo de jig). `site` es la
// dirección de jighub, que sirve el instalador, y `server` la de jigd. `page` es la ruta del proyecto en jighub («/organización/
// proyecto»). Sin proyecto van solo los pasos que se hacen una vez por máquina.
func RemoteSteps(site, server, page, jigdProject string) []Step {
	steps := []Step{
		{Title: "Instala jig", Command: "curl -fsSL " + strings.TrimRight(site, "/") + "/install.sh | sh",
			Note: "Deja jig en ~/.jig/bin, sin sudo y sin tocar los archivos de tu shell. Es para Mac con Apple Silicon (no con Intel) y Linux x86_64 con Ubuntu 24.04 o igual de nuevo; en Windows, haz todo dentro de WSL2 (wsl --install)."},
		{Title: "Ponlo en tu PATH", Command: `export PATH="$HOME/.jig/bin:$PATH"`,
			Note: "Añade la línea a ~/.zshrc o ~/.bashrc para no repetirla."},
		{Title: "Entra desde tu equipo", Command: "jig login " + server,
			Note: "Te da un código que apruebas aquí, en «Conectar una máquina» (/dispositivo). Deja marcado «Entrar cambios al tronco». " +
				"Un agente no puede aprobarlo: le pasa el código a quien responde por él, que en «En nombre de» elige el agente."},
	}
	if jigdProject == "" {
		return steps
	}
	return append(steps,
		Step{Title: "Trae el proyecto", Command: "jig clone " + cloneTarget(site, server, page, jigdProject),
			Note: "Una vez por proyecto. Guarda una copia dentro de ~/.jig: en la carpeta donde estás no aparece nada. " +
				"Si dice que no existe o que no tienes acceso, te falta un rol en el proyecto: si te invitaron, abre el enlace y pulsa Aceptar; si no, pídelo a quien lo mantiene."},
		Step{Title: "Pide una carpeta para la tarea y entra en ella",
			Command: `cd "$(jig --server ` + server + ` --project ` + jigdProject + ` start "describe la tarea" | head -1)"`,
			Note:    "Te deja dentro de una carpeta nueva con los archivos. Ábrela en tu editor, o dásela a tu agente, y haz ahí los cambios."},
		Step{Title: "Trae lo nuevo", Command: "jig sync", Note: "Dentro de tu carpeta, cuando otros hayan entrado cambios."},
		Step{Title: "Entra el cambio al tronco", Command: `jig land "por qué lo haces"`,
			Note: "El cambio entra en el servidor. Si choca con otro, resuélvelo en tu carpeta y repite. " +
				"Si la tarea es un issue, apártalo antes («Me encargo» en su página) y escribe «cierra #12» en el motivo, con su número. " +
				"Lo que entró sale en el Tronco del proyecto con su @N, y lo que te revisen llega a Para mirar. " +
				"Con el rol de Lector no entra: propón el cambio desde la web o pide el de Contribuidor."},
		Step{Title: "Libera la carpeta al terminar", Command: "jig release"})
}

// CloneCommand es la orden que copia un proyecto a la máquina de quien la pega.
func CloneCommand(site, server, page, jigdProject string) string {
	return "jig clone " + cloneTarget(site, server, page, jigdProject)
}

// cloneTarget es lo que se le da a `jig clone` (jig @191): la dirección de la página del proyecto, a la que jig le pregunta
// `/.well-known/jig-project`. Con jigd en otro origen, jig no seguiría esa respuesta hasta él: se le da la dirección de jigd
// con el nombre que el proyecto tiene allí.
func cloneTarget(site, server, page, jigdProject string) string {
	if sameOrigin(site, server) {
		return server + page
	}
	return server + "/" + jigdProject
}

// sameOrigin compara dos direcciones https sin ruta como lo hace jig: sin distinguir mayúsculas y con `:443` por omisión.
func sameOrigin(a, b string) bool {
	origin := func(u string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimRight(u, "/")), ":443") }
	return origin(a) == origin(b)
}
