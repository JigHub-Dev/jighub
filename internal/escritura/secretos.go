package escritura

// El freno de lo que parece una clave: el mismo para lo que se escribe (`Check`) y para lo que se propone.

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/secretos"
	"jighub/internal/udiff"
)

// looksSecret dice dónde parece haber una clave en un archivo entero, sin su valor; vacío si no lo parece.
func looksSecret(p string, content []byte) string {
	if len(content) > SecretScanMax {
		return p + " (" + Unscanned + ")"
	}
	if line, kind := SecretLine(p, content); line > 0 {
		return secretAt(p, line, kind)
	}
	if SecretName(p) {
		return p + " (por su nombre)"
	}
	return ""
}

func secretAt(p string, line int, kind string) string {
	return fmt.Sprintf("%s, línea %d (parece %s)", p, line, kind)
}

func possibleSecret(paths, seenAt []string) *Refusal {
	no := refuse(http.StatusUnprocessableEntity, "possible_secret", "%s", secretsMessage(seenAt))
	no.Paths = paths
	return no
}

// ProposalSecrets es el freno de una propuesta, que llega en archivos enteros o en un parche: nil si no hay nada que confirmar.
// Los nombres que jig no deja entrar de ninguna forma los rechaza la propuesta, con su propio porqué. Del parche solo se miran
// las líneas que añade; un parche que no se lee lo rechaza también la propuesta.
func ProposalSecrets(files []Change, patch string, allow []string) *Refusal {
	var paths, seenAt []string
	note := func(p, where string) {
		if where != "" && !slices.Contains(paths, p) {
			paths, seenAt = append(paths, p), append(seenAt, where)
		}
	}
	skip := func(p string) bool { return slices.Contains(allow, p) || udiff.BlockedName(p) }
	for _, f := range files {
		if !f.Delete && !skip(f.Path) {
			note(f.Path, looksSecret(f.Path, f.Content))
		}
	}
	if patch != "" {
		parsed, err := udiff.ParsePatch(patch)
		if err != nil {
			parsed = nil
		}
		for _, f := range parsed {
			if f.Op == "delete" || skip(f.Path) {
				continue
			}
			note(f.Path, addedSecret(f.Path, f.Hunks))
			if f.Op == "add" || f.Op == "rename" {
				if SecretName(f.Path) {
					note(f.Path, f.Path+" (por su nombre)")
				}
			}
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return possibleSecret(paths, seenAt)
}

// addedSecret busca una clave en las líneas que los tramos añaden, con el número de línea que tendrán. Cada tramo se mira
// entero como queda (contexto y añadido), porque una clave privada ocupa varias líneas, y cuenta lo que toca una añadida.
func addedSecret(p, hunks string) string {
	var lines []string
	var added []bool
	first := 0 // la línea, en el archivo que queda, de la primera de lines
	look := func() string {
		if !slices.Contains(added, true) {
			return ""
		}
		for _, h := range secretos.Detectar(p, []byte(strings.Join(lines, "\n"))) {
			if slices.Contains(added[h.Linea-1:min(h.Hasta, len(added))], true) {
				return secretAt(p, first+h.Linea-1, h.Parece())
			}
		}
		return ""
	}
	for _, l := range strings.Split(hunks, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			if where := look(); where != "" {
				return where
			}
			lines, added = lines[:0], added[:0]
			// «@@ -a,b +c,d @@»: c es la primera línea del lado nuevo.
			_, after, _ := strings.Cut(l, " +")
			end := strings.IndexAny(after, ", ")
			if end > 0 {
				first, _ = strconv.Atoi(after[:end])
			}
		case strings.HasPrefix(l, "-"), strings.HasPrefix(l, `\`):
		case strings.HasPrefix(l, "+"):
			lines, added = append(lines, l[1:]), append(added, true)
		default:
			lines, added = append(lines, strings.TrimPrefix(l, " ")), append(added, false)
		}
	}
	return look()
}
