package escritura

// El freno de claves del editor de la web y de las sugerencias: solo cuenta lo que la edición trae de nuevo, para que tocar un archivo que ya tenía
// una clave de ejemplo no pida confirmarla cada vez.

import (
	"bytes"
	"slices"

	"jighub/internal/proposals"
	"jighub/internal/secretos"
	"jighub/internal/udiff"
)

// Aplicar sugerencias, parches y lo de un derivado lo hace internal/proposals, que no puede importar este paquete: el freno se le pone aquí.
func init() { proposals.SecretsBrake = editedSecrets }

// editedSecrets es AddedSecret sobre lo que se va a cambiar: nil, o el *Refusal `possible_secret` con lo que falta confirmar.
func editedSecrets(edits []proposals.SecretEdit, allow []string) error {
	var paths, seenAt []string
	for _, e := range edits {
		if slices.Contains(allow, e.Path) {
			continue
		}
		if where := AddedSecret(e.Path, e.Old, e.New, e.Named); where != "" {
			paths, seenAt = append(paths, e.Path), append(seenAt, where)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return possibleSecret(paths, seenAt)
}

// AddedSecret dice qué parece una clave entre lo que now trae y old no tenía (old nil: el archivo es nuevo); vacío si nada.
// named: llega con un nombre nuevo (archivo creado o renombrado), que entonces también cuenta.
func AddedSecret(p string, old, now []byte, named bool) string {
	if len(now) > SecretScanMax && !bytes.Equal(old, now) {
		return p + " (" + Unscanned + ")"
	}
	if found := secretos.Nuevos(p, old, now); len(found) > 0 {
		return secretAt(p, found[0].Linea, found[0].Parece())
	}
	// Los nombres que jig no deja entrar de ninguna forma los dice jig, con su porqué.
	if named && SecretName(p) && !udiff.BlockedName(p) {
		return p + " (por su nombre)"
	}
	return ""
}
