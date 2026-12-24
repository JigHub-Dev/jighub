package escritura

// El freno de claves del editor de la web y de las sugerencias: solo cuenta lo que la edición trae de nuevo, para que tocar un archivo que ya tenía
// una clave de ejemplo no pida confirmarla cada vez.

import (
	"bytes"

	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/secretos"
)

// Aplicar sugerencias, parches y lo de un derivado lo hace internal/proposals, que no puede importar este paquete: el freno se le pone aquí.
func init() { proposals.SecretsBrake = editedSecrets }

// editedSecrets es AddedSecret sobre lo que se va a cambiar: nil, o el *Refusal `possible_secret` con lo que falta confirmar.
func editedSecrets(rule reglaclaves.Rule, edits []proposals.SecretEdit, allow []string) error {
	var paths, seenAt []string
	rule = rule.Confirm(allow...)
	for _, e := range edits {
		if where := AddedSecret(rule, e.Path, e.Old, e.New, e.Named); where != "" {
			paths, seenAt = append(paths, e.Path), append(seenAt, where)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return secretsRefusal(rule, paths, seenAt)
}

// AddedSecret dice qué parece una clave entre lo que now trae y old no tenía (old nil: el archivo es nuevo); vacío si nada.
// named: llega con un nombre nuevo (archivo creado o renombrado), que entonces también cuenta.
func AddedSecret(rule reglaclaves.Rule, p string, old, now []byte, named bool) string {
	if rule.AsksContent(p) {
		if len(now) > SecretScanMax && !bytes.Equal(old, now) {
			if !rule.Confirmed(p) {
				return p + " (" + Unscanned + ")"
			}
		} else if found := secretos.Nuevos(p, old, now, rule.Except(p)); len(found) > 0 {
			return SecretAt(p, found[0].Linea, found[0].Parece())
		}
	}
	// Los nombres que la regla frena los rechaza otro, con su porqué.
	if named && rule.AsksName(p) && !rule.Blocks(p) {
		return p + byName
	}
	return ""
}
