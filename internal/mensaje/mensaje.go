// Package mensaje separa el mensaje de un cambio en lo que se lista (su primera línea útil) y lo que se lee al abrirlo, y
// esconde los correos que traiga. El mensaje llega de jig entero, con sus saltos y sus avales.
package mensaje

import (
	"context"
	"regexp"
	"strings"

	"jighub/internal/textos"
)

// SinTitulo es lo que se lista de un mensaje que solo trae avales: un título vacío dejaría la fila sin nada que abrir.
const SinTitulo = "Sin motivo" // idioma: no: EnIdioma lo traduce al pintar

const oculto = "(correo oculto)" // idioma: no: EnIdioma lo traduce al pintar

var (
	// aval es una línea que firma el cambio o dice con qué se escribió: no cuenta por qué se hizo.
	aval = regexp.MustCompile(`(?i)^(?:(?:co-authored-by|co-developed-by|signed-off-by|reviewed-by|acked-by|tested-by|reported-by|suggested-by|helped-by|claude-session|change-id|jig-tx)\s*:|(?:🤖\s*)?generated with \[)`)
	// avalPegado es una firma que llegó en la misma línea que el motivo. Exige el correo, para no cortar un motivo que solo la
	// nombra.
	avalPegado = regexp.MustCompile(`(?i)\s+(?:co-authored-by|signed-off-by)\s*:[^<>]*<[^<>\s]+@[^<>\s]+>.*$`)
	// firma es el «<correo>» que acompaña a un nombre: se quita entero y queda el nombre.
	firma = regexp.MustCompile(`[ \t]*<[^<>\s]+@[^<>\s]+>`)
	// correo es una dirección suelta. No casa con «paquete@1.2.3» ni con «@2..@6.diff».
	correo = regexp.MustCompile(`[\p{L}\p{N}](?:[\p{L}\p{N}._%+-]*[\p{L}\p{N}_+-])?@[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?(?:\.[\p{L}\p{N}-]+)*\.\p{L}{2,}`)
)

// SinCorreos quita de s las direcciones de correo. La de un remoto git (git@servidor) no es de nadie y se queda.
func SinCorreos(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	s = firma.ReplaceAllString(s, "")
	return correo.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "git@") {
			return m
		}
		return oculto
	})
}

// Titulo es lo que se lista de un mensaje: su primera línea que no es un aval, sin correos. Vacío si el mensaje lo está.
func Titulo(m string) string {
	titulo, _, _ := partes(m)
	if titulo == "" {
		if strings.TrimSpace(m) == "" {
			return ""
		}
		return SinTitulo
	}
	return SinCorreos(titulo)
}

// Cuerpo es el resto del mensaje, con sus saltos y sus avales. Trae los correos que tenga: a quien no es miembro se le enseña
// pasado por SinCorreos.
func Cuerpo(m string) string {
	_, antes, despues := partes(m)
	lineas := append(antes, despues...)
	for len(lineas) > 0 && strings.TrimSpace(lineas[0]) == "" {
		lineas = lineas[1:]
	}
	return strings.TrimRight(strings.Join(lineas, "\n"), " \t\n")
}

// partes da la línea del título y las que van antes y después de ella.
func partes(m string) (titulo string, antes, despues []string) {
	lineas := strings.Split(strings.ReplaceAll(m, "\r\n", "\n"), "\n")
	for i, l := range lineas {
		t := strings.TrimSpace(l)
		if t == "" || aval.MatchString(t) {
			continue
		}
		despues = lineas[i+1:]
		if at := avalPegado.FindStringIndex(t); at != nil {
			despues = append([]string{strings.TrimSpace(t[at[0]:])}, despues...)
			t = t[:at[0]]
		}
		return t, lineas[:i:i], despues
	}
	return "", lineas, nil
}

// SinCorreosP es SinCorreos para un dato que puede faltar. No toca el de origen, que puede estar en una caché.
func SinCorreosP(s *string) *string {
	if s == nil {
		return nil
	}
	limpio := SinCorreos(*s)
	return &limpio
}

// EnIdioma traduce al idioma de ctx lo que este paquete pone en un título o en un texto: SinTitulo y el correo escondido.
func EnIdioma(ctx context.Context, s string) string {
	if s == SinTitulo {
		return textos.ProyectoBaseBSinMotivo.T(ctx)
	}
	return strings.ReplaceAll(s, oculto, textos.ProyectoBaseBCorreoOculto.T(ctx))
}
