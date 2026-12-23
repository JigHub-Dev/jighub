package terminal

import (
	"encoding/json"
	"strings"
)

// marcaDeCampo es la marca de jh que manda cada campo de `error.details.set`; %s es el valor que pide la API.
var marcaDeCampo = map[string]string{
	"allow_mass_delete":      "--borrado-masivo",
	"allow_secrets":          "--permitir-secretos %s",
	"confirm":                "--cerrar",
	"confirm_uses":           "--usos %s",
	"confirm_values":         "--valores %s",
	"confirm_visibility":     "--publicar",
	"replace":                "--reemplazar %s",
	"source.confirm_private": "--publicar-privado",
}

// pistaDeMarca dice qué marca poner ante un «no» por falta de confirmación; «» si la respuesta no la pide.
func pistaDeMarca(detalles json.RawMessage) string {
	var d struct {
		Set map[string]json.RawMessage `json:"set"`
	}
	if len(detalles) == 0 || json.Unmarshal(detalles, &d) != nil {
		return ""
	}
	pista := ""
	for campo, valor := range d.Set {
		if marca := marcaDeCampo[campo]; marca != "" {
			texto := string(valor)
			var lista []string
			if (campo == "replace" || campo == "allow_secrets") && json.Unmarshal(valor, &lista) == nil { // como se escribe en la marca
				texto = strings.Join(lista, ",")
			}
			pista += "\nCon jh: " + strings.Replace(marca, "%s", linea(texto), 1) + ". Ponlo solo si es lo que quieres."
		}
	}
	return pista
}
