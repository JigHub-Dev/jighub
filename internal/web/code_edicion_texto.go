package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/udiff"
	"jighub/internal/web/vistas/vbase"
)

// Funciones puras de la edición de archivos desde la web: saltos de línea, rutas, texto válido y el diff que se muestra.
// El flujo (permisos, jig, propuestas) está en code_edicion.go.

// eolOf dice con qué saltos está escrito un archivo: «crlf» si la mayoría de sus saltos son «\r\n», si no «lf». mixed avisa de
// que hay de los dos (al guardar quedan todos con el mayoritario).
func eolOf(b []byte) (eol string, mixed bool) {
	crlf := bytes.Count(b, []byte("\r\n"))
	lf := bytes.Count(b, []byte("\n")) - crlf
	if crlf > 0 && crlf >= lf {
		return "crlf", lf > 0
	}
	return "lf", crlf > 0
}

// withEOL escribe un texto con saltos «\n» con los saltos del archivo original.
func withEOL(lf, eol string) string {
	if eol == "crlf" {
		return strings.ReplaceAll(lf, "\n", "\r\n")
	}
	return lf
}

// contentHash es la huella con la que el formulario recuerda qué versión del archivo se abrió.
func contentHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// validHash comprueba la huella que trae el formulario: vacía (archivo nuevo), el SHA-256 del contenido (64 cifras hexadecimales) o,
// para un archivo que no se lee entero (más de 1 MiB), «jig:» y el hash que jig da en `cat`.
func validHash(h string) bool {
	if h == "" {
		return true
	}
	if rest, ok := strings.CutPrefix(h, "jig:"); ok {
		if rest == "" || len(rest) > 128 {
			return false
		}
		for _, r := range rest {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' || r == ':' || r == '.') {
				return false
			}
		}
		return true
	}
	if len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

// ---------- diff que se muestra ----------

// maxDiffLines acota el HTML de un diff enorme.
const maxDiffLines = 3000

// diffLines parte el texto de `udiff.Make` en líneas para pintarlas. El segundo valor dice cuántas se dejaron fuera por el tope.
func diffLines(text string) ([]vbase.DiffLine, int) {
	if text == "" {
		return nil, 0
	}
	raw := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	out := make([]vbase.DiffLine, 0, min(len(raw), maxDiffLines))
	for _, l := range raw {
		if len(out) == maxDiffLines {
			break
		}
		switch {
		case strings.HasPrefix(l, "@@"):
			out = append(out, vbase.DiffLine{Kind: 'h', Text: l})
		case l == "":
			out = append(out, vbase.DiffLine{Kind: ' '})
		case l[0] == '+' || l[0] == '-' || l[0] == ' ' || l[0] == '\\':
			out = append(out, vbase.DiffLine{Kind: l[0], Text: l[1:]})
		default:
			out = append(out, vbase.DiffLine{Kind: ' ', Text: l})
		}
	}
	return out, len(raw) - len(out)
}

// diffOf es el diff entre dos textos, ya normalizados a «\n», listo para pintar.
func diffOf(ctx context.Context, oldLF, newLF string) (lines []vbase.DiffLine, added, removed, hidden int) {
	r := udiff.Make(ctx, oldLF, newLF)
	switch {
	case r.Skipped:
		return []vbase.DiffLine{{Kind: 'h', Text: proposals.NotComparedNote}}, 0, 0, 0
	case r.Busy:
		return []vbase.DiffLine{{Kind: 'h', Text: "Sin comparar: hay demasiadas comparaciones a la vez. Recarga en unos segundos."}}, 0, 0, 0
	}
	lines, hidden = diffLines(r.Text)
	return lines, r.Added, r.Removed, hidden
}
