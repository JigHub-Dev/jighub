package secretos

import (
	"slices"
	"strings"
)

// Tapado es lo que queda detrás del prefijo público de un secreto de jighub.
const Tapado = "••••••"

// propioMin es lo que basta detrás del prefijo para taparlo: un secreto recortado no llega al largo que pide el formato.
const propioMin = 8

// TaparPropios tapa los secretos de jighub de un texto que va a salir por un sitio sin marcado propio (el registro, el envío
// de la auditoría, el transporte del correo): jh_pat_••••••. Usa los prefijos del formato «jighub» y no pide límite de palabra,
// así que también vale sobre texto escapado (JSON, direcciones) sin descodificarlo. Tapar de más no cuesta nada.
func TaparPropios(texto string) string {
	if !strings.Contains(texto, "jh_") {
		return texto
	}
	prefijos := Por("jighub").Prefijos
	var out strings.Builder
	done := 0 // hasta dónde está copiado o tapado
	for at := 0; ; {
		i := strings.Index(texto[at:], "jh_")
		if i < 0 {
			break
		}
		at += i
		j := slices.IndexFunc(prefijos, func(p string) bool { return strings.HasPrefix(texto[at:], p) })
		if j < 0 {
			at += len("jh_")
			continue
		}
		from := at + len(prefijos[j])
		end := from
		for end < len(texto) && alfanumerico(texto[end]) {
			end++
		}
		if end-from >= propioMin {
			out.WriteString(texto[done:from])
			out.WriteString(Tapado)
			done = end
		}
		at = end
	}
	if done == 0 {
		return texto
	}
	out.WriteString(texto[done:])
	return out.String()
}

func alfanumerico(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
