package escritura

// El freno de claves del editor de la web y de las sugerencias: solo cuenta lo que la edición trae de nuevo, para que tocar un archivo que ya tenía
// una clave de ejemplo no pida confirmarla cada vez.

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/udiff"
)

// Aplicar sugerencias lo hace internal/proposals, que no puede importar este paquete: el freno se le pone aquí.
func init() { proposals.SecretsBrake = editedSecrets }

// editedSecrets es AddedSecret sobre lo que se va a cambiar: nil, o el *Refusal `possible_secret` con lo que falta confirmar.
func editedSecrets(edits []proposals.SecretEdit, allow []string) error {
	var paths, seenAt []string
	for _, e := range edits {
		if slices.Contains(allow, e.Path) {
			continue
		}
		if where := AddedSecret(e.Path, e.Old, e.New, false); where != "" {
			paths, seenAt = append(paths, e.Path), append(seenAt, where)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return possibleSecret(paths, seenAt)
}

var (
	keyEnd = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)
	// keyBody es una línea de dentro de una clave: base64, vacía o una cabecera de PEM o PGP, suelta o entre comillas.
	keyBody = regexp.MustCompile("^[ \t]*[\"'`]?(?:[A-Za-z0-9+/=]*|(?:Proc-Type|DEK-Info|Version|Comment|MessageID|Hash|Charset): [^\r\n]*)" +
		"(?:\\\\r|\\\\n)*[\"'`]?[ \t]*[+,;\\\\]?[ \t]*\r?$")
)

// secretValue es lo que distingue al hallazgo i de text para saber si ya estaba. De un token, él mismo. De una clave privada,
// el bloque entero: la cabecera es igual en todas y lo secreto va debajo, así que cambiar cualquier línea de dentro cuenta.
func secretValue(text []byte, found [][]int, i int) string {
	at := found[i]
	if text[at[0]] != '-' {
		return string(text[at[0]:at[1]])
	}
	next := len(text)
	if i+1 < len(found) {
		next = found[i+1][0]
	}
	return strings.ReplaceAll(string(text[at[0]:keyBlockEnd(text[:next], at[1])]), "\r\n", "\n")
}

// keyBlockEnd es dónde acaba el bloque cuya cabecera termina en from: tras su línea END o, si no la tiene, tras la última
// línea seguida que parece de una clave.
func keyBlockEnd(text []byte, from int) int {
	if end := keyEnd.FindIndex(text[from:]); end != nil {
		return from + end[1]
	}
	end := len(text)
	if n := bytes.IndexByte(text[from:], '\n'); n >= 0 {
		end = from + n
	}
	for end < len(text) {
		line := text[end+1:]
		if n := bytes.IndexByte(line, '\n'); n >= 0 {
			line = line[:n]
		}
		if !keyBody.Match(line) {
			break
		}
		end += 1 + len(line)
	}
	return end
}

// AddedSecret dice qué parece una clave entre lo que now trae y old no tenía (old nil: el archivo es nuevo); vacío si nada.
// named: llega con un nombre nuevo (archivo creado o renombrado), que entonces también cuenta.
func AddedSecret(p string, old, now []byte, named bool) string {
	if len(now) > SecretScanMax && !bytes.Equal(old, now) {
		return p + " (" + Unscanned + ")"
	}
	// Las que ya estaban se juntan una vez: buscar cada una en el archivo de antes costaría su tamaño por cada hallazgo.
	had := map[string]bool{}
	found := secretMatches(old)
	for i := range found {
		had[secretValue(old, found, i)] = true
	}
	found = secretMatches(now)
	for i, at := range found {
		if !had[secretValue(now, found, i)] {
			_, kind := SecretLine(now[at[0]:at[1]])
			return secretAt(p, 1+bytes.Count(now[:at[0]], []byte("\n")), kind)
		}
	}
	// Los nombres que jig no deja entrar de ninguna forma los dice jig, con su porqué.
	if named && SecretName(p) && !udiff.BlockedName(p) {
		return p + " (por su nombre)"
	}
	return ""
}
