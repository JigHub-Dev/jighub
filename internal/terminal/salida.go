package terminal

// Todo lo que el programa imprime pasa por aquí. El texto del servidor lo escribe cualquiera (un título, un comentario, un
// diff, un mensaje de error) y una terminal obedece lo que recibe: mover el cursor, cambiar el portapapeles (OSC 52), poner
// enlaces (OSC 8) o reordenar lo que se lee (marcas de dirección). No se interpretan secuencias: se quita el carácter que las
// hace órdenes, y lo que quede se ve como texto, que además delata el intento.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"jighub/internal/firmado"
)

// peligroso dice si un carácter manda algo a la terminal o esconde texto: C0 (salvo salto y tabulador), DEL, C1, los
// invisibles y de dirección (categoría Cf y el bloque de etiquetas) y los separadores de línea de Unicode.
func peligroso(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20 || (r >= 0x7f && r <= 0x9f):
		return true
	case r == 0x2028 || r == 0x2029 || (r >= 0xe0000 && r <= 0xe007f):
		return true
	}
	return unicode.Is(unicode.Cf, r)
}

// limpiar quita lo peligroso. Los unidores de ancho cero (U+200C y U+200D) se quedan: forman emojis y letras de otros
// idiomas. Un byte que no es UTF-8 sale como «�»: suelto, algunas terminales lo leen como un control de 8 bits.
func limpiar(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == utf8.RuneError && n == 1:
			b.WriteRune(utf8.RuneError)
		case r == 0x200c || r == 0x200d || !peligroso(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// secretos son los valores que no se imprimen aunque el servidor los repita.
type secretos []string

func (s *secretos) anota(v ...string) {
	for _, x := range v {
		if len(x) >= 8 {
			*s = append(*s, x)
		}
	}
}

func (s *secretos) tapa(t string) string {
	for _, x := range *s {
		t = strings.ReplaceAll(t, x, "[oculto]")
	}
	return t
}

// forma es cualquier token de jighub escrito entero.
var forma = regexp.MustCompile(`jh_[a-z]{3}_[A-Za-z0-9]{16,}`)

// filtro es el único camino a la salida y a los errores. Cada Write es un texto entero (fmt escribe de una vez).
type filtro struct {
	w       io.Writer
	ocultos *secretos
	errores bool // en los errores se tapa además cualquier cosa con forma de token
}

func (f filtro) Write(p []byte) (int, error) {
	t := f.ocultos.tapa(limpiar(string(p))) // primero limpiar: un control en medio no deja que el secreto pase sin verse
	if f.errores {
		t = forma.ReplaceAllString(t, "[oculto]")
	}
	if _, err := io.WriteString(f.w, t); err != nil {
		return 0, err
	}
	return len(p), nil
}

// escribeJSON vuelve a codificar la respuesta del servidor y escapa como \uXXXX lo que la terminal obedecería: el valor no
// cambia para quien lo lee como JSON. Recibe el destino sin filtrar porque el filtro quitaría en vez de escapar.
func escribeJSON(w io.Writer, ocultos *secretos, datos []byte) error {
	dec := json.NewDecoder(bytes.NewReader(datos))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("el servidor contestó algo que no es JSON")
	}
	if r, ok := w.(*recortada); ok { // --campos (campos.go)
		recortado, err := r.campos.recorta(v)
		if err != nil {
			r.mal = uso(err.Error() + " La orden ya se hizo: --campos solo recorta lo que se enseña.")
			return r.mal
		}
		v, w = recortado, r.Writer
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	var out strings.Builder
	out.Grow(buf.Len())
	for _, r := range buf.String() {
		switch {
		case r != '\n' && (peligroso(r) || r == '\t'):
			if r > 0xffff {
				a, b := utf16.EncodeRune(r)
				fmt.Fprintf(&out, `\u%04x\u%04x`, a, b)
			} else {
				fmt.Fprintf(&out, `\u%04x`, r)
			}
		default:
			out.WriteRune(r)
		}
	}
	_, err := io.WriteString(w, ocultos.tapa(out.String()))
	return err
}

// linea deja un campo de una sola línea en una sola línea: un título con saltos no puede fingir más filas de la lista.
func linea(s string) string { return strings.Join(strings.Fields(limpiar(s)), " ") }

// motivoCorto es el motivo de un cambio en una línea: de uno unido desde una propuesta, el título y de cuál viene.
func (p *peticion) motivoCorto(s string) string {
	return linea(firmado.Corto(s, p.tr("de la propuesta #")))
}

// bloque sangra un texto largo de otra persona: sus líneas no se confunden con las del programa.
func bloque(s string) string {
	s = strings.TrimRight(limpiar(strings.ReplaceAll(s, "\r\n", "\n")), "\n")
	if s == "" {
		return ""
	}
	return "  | " + strings.ReplaceAll(s, "\n", "\n  | ") + "\n"
}
