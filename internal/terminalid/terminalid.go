// Package terminalid es cómo se llama el programa de terminal de jighub. No importa nada de jighub: lo usan el programa
// (internal/terminal) y el servidor (la pantalla que aprueba su entrada y la ayuda).
package terminalid

import "strconv"

// Nombre es la orden que se teclea. Es provisional: cambiarlo aquí cambia la ayuda del programa, la carpeta donde guarda la
// sesión, la variable que la cambia y los textos del servidor.
const Nombre = "jh"

// ClientID es el cliente OAuth propio del programa (fila de oauth_apps con `builtin`). No depende del nombre.
const ClientID = "jighub-terminal"

// NextVersion es la orden que sube otra versión de la propuesta number desde su derivado. trunk vacío o `principal` no se
// dice; confirm, cuando quien lee la propuesta no ve el derivado: sin ella la orden no envía nada.
func NextVersion(derived, trunk string, number, version int, confirm bool) string {
	c := Nombre + " proponer --derivado " + derived
	if trunk != "" && trunk != "principal" {
		c += " --tronco " + trunk
	}
	c += " --propuesta " + strconv.Itoa(number) + " --de " + strconv.Itoa(version)
	if confirm {
		c += " --publicar-privado"
	}
	return c
}

// JigPush son los argumentos de la orden de jig que sube un proyecto de jig a jighub: `jig push <url> <destino>`
// (contrato de la 307, §8). Es la única definición: de aquí la toman la web, la ayuda, la API, MCP y jh. Con --dry-run solo
// mira, y la primera subida entra con --confirm <id>.
func JigPush(url, destino string, opciones ...string) []string {
	return append([]string{"push", url, destino}, opciones...)
}
