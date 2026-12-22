// Package terminalid es cómo se llama el programa de terminal de jighub. No importa nada: lo usan el programa
// (internal/terminal) y el servidor (la pantalla que aprueba su entrada y la ayuda).
package terminalid

// Nombre es la orden que se teclea. Es provisional: cambiarlo aquí cambia la ayuda del programa, la carpeta donde guarda la
// sesión, la variable que la cambia y los textos del servidor.
const Nombre = "jh"

// ClientID es el cliente OAuth propio del programa (fila de oauth_apps con `builtin`). No depende del nombre.
const ClientID = "jighub-terminal"
