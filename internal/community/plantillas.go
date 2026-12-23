package community

// Textos de partida para los archivos de comunidad: lo que se ofrece a quien quiere añadir lo que le falta a su proyecto.
// Son un borrador con huecos que hay que rellenar, no una política que jighub imponga.

import (
	"embed"
	"strings"
)

//go:embed plantillas_comunidad/*.md
var starterFS embed.FS

// WelcomeKey es la clave del texto de partida del saludo, que no es un estándar.
const WelcomeKey = "saludo"

// starterKeys son las claves con texto de partida (las de StandardsOf, más el saludo).
var starterKeys = map[string]bool{"readme": true, "guia": true, "conducta": true, "seguridad": true, "soporte": true, "plantillas-issue": true, "plantilla-propuesta": true, WelcomeKey: true}

// StarterText es el texto de partida de key con el nombre del proyecto puesto. Falso si no hay.
func StarterText(key, name string) (string, bool) {
	if !starterKeys[key] {
		return "", false
	}
	b, err := starterFS.ReadFile("plantillas_comunidad/" + key + ".md")
	if err != nil {
		return "", false
	}
	return strings.ReplaceAll(string(b), "{{nombre}}", name), true
}
