package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/proposals"
	"jighub/internal/udiff"
)

// Funciones puras de la edición de archivos desde la web: saltos de línea, rutas, texto válido y el diff que se muestra.
// El flujo (permisos, jig, propuestas) está en code_edicion.go.

const (
	maxEditBytes = 1 << 20 // un archivo editable pesa hasta 1 MiB
	maxEditPath  = 1024    // bytes de una ruta
	maxEditSeg   = 255     // bytes de cada tramo de una ruta
)

// toLF lleva todos los saltos de línea a «\n»: es lo que el editor enseña y lo que se compara.
func toLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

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

// modeExec dice si el modo de jig («0755») tiene algún bit de ejecución.
func modeExec(mode string) bool {
	n, err := strconv.ParseUint(strings.TrimSpace(mode), 8, 32)
	return err == nil && n&0o111 != 0
}

const msgEditTooBig = "El archivo pesa más de 1 MiB: el editor web solo abre archivos de texto de hasta ese tamaño."

// editableText dice por qué un contenido no se puede editar como texto; vacío si sí.
func editableText(b []byte) string {
	switch {
	case len(b) > maxEditBytes:
		return msgEditTooBig
	case bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b):
		return "Es un archivo binario o no está en UTF-8: el editor web solo abre texto."
	}
	return ""
}

// checkEditPath normaliza la ruta que escribe la persona y rechaza las que no valen. El texto del error se muestra tal cual.
func checkEditPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	switch {
	case p == "":
		return "", errors.New("Escribe la ruta del archivo, por ejemplo docs/guia.md.")
	case strings.HasPrefix(p, "/"):
		return "", errors.New("La ruta es relativa al proyecto: no empieces con «/».")
	case strings.HasSuffix(p, "/"):
		return "", errors.New("La ruta tiene que terminar en el nombre del archivo, no en «/».")
	case strings.Contains(p, "\\"):
		return "", errors.New("Usa «/» para separar carpetas, no «\\».")
	case len(p) > maxEditPath:
		return "", fmt.Errorf("La ruta es demasiado larga (hasta %d caracteres).", maxEditPath)
	case !utf8.ValidString(p):
		return "", errors.New("La ruta no es texto UTF-8 válido.")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("La ruta no puede llevar caracteres de control.")
		}
	}
	clean, err := cleanPath(p)
	if err != nil || clean != p {
		return "", errors.New("La ruta no puede llevar «.», «..» ni tramos vacíos: escríbela como docs/guia.md.")
	}
	for _, seg := range strings.Split(p, "/") {
		if len(seg) > maxEditSeg {
			return "", fmt.Errorf("Un tramo de la ruta es demasiado largo (hasta %d caracteres).", maxEditSeg)
		}
	}
	if err := udiff.ValidPath(p); errors.Is(err, udiff.ErrHiddenRune) {
		return "", errors.New("La ruta no puede llevar caracteres invisibles o que cambien el orden en que se lee.")
	} else if err != nil {
		return "", errors.New("Esa ruta está reservada: jig usa .jig y .git para sus cosas.")
	}
	return p, nil
}

// ---------- diff que se muestra ----------

// DiffLine es una línea del diff unificado de `udiff.Make`: Kind es «h» (encabezado de tramo), «+», «-», «␠» (contexto) o «\» (aviso de final).
type DiffLine struct {
	Kind byte
	Text string
}

// maxDiffLines acota el HTML de un diff enorme.
const maxDiffLines = 3000

// diffLines parte el texto de `udiff.Make` en líneas para pintarlas. El segundo valor dice cuántas se dejaron fuera por el tope.
func diffLines(text string) ([]DiffLine, int) {
	if text == "" {
		return nil, 0
	}
	raw := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	out := make([]DiffLine, 0, min(len(raw), maxDiffLines))
	for _, l := range raw {
		if len(out) == maxDiffLines {
			break
		}
		switch {
		case strings.HasPrefix(l, "@@"):
			out = append(out, DiffLine{Kind: 'h', Text: l})
		case l == "":
			out = append(out, DiffLine{Kind: ' '})
		case l[0] == '+' || l[0] == '-' || l[0] == ' ' || l[0] == '\\':
			out = append(out, DiffLine{Kind: l[0], Text: l[1:]})
		default:
			out = append(out, DiffLine{Kind: ' ', Text: l})
		}
	}
	return out, len(raw) - len(out)
}

func (l DiffLine) Class() string {
	switch l.Kind {
	case '+':
		return "ed-l ed-add"
	case '-':
		return "ed-l ed-del"
	case 'h':
		return "ed-l ed-hunk"
	case '\\':
		return "ed-l ed-fin"
	}
	return "ed-l"
}

// Sign es el signo que se pinta delante de la línea (no depende del color).
func (l DiffLine) Sign() string {
	switch l.Kind {
	case '+', '-':
		return string(l.Kind)
	case ' ':
		return " "
	}
	return ""
}

// diffOf es el diff entre dos textos, ya normalizados a «\n», listo para pintar.
func diffOf(ctx context.Context, oldLF, newLF string) (lines []DiffLine, added, removed, hidden int) {
	r := udiff.Make(ctx, oldLF, newLF)
	switch {
	case r.Skipped:
		return []DiffLine{{Kind: 'h', Text: proposals.NotComparedNote}}, 0, 0, 0
	case r.Busy:
		return []DiffLine{{Kind: 'h', Text: "Sin comparar: hay demasiadas comparaciones a la vez. Recarga en unos segundos."}}, 0, 0, 0
	}
	lines, hidden = diffLines(r.Text)
	return lines, r.Added, r.Removed, hidden
}
