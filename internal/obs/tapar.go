package obs

import (
	"fmt"
	"log/slog"
	"regexp"

	"jighub/internal/secretos"
)

// Los secretos que jighub lleva en sus direcciones no llegan al registro. Se tapan en el escritor (ctxHandler), así que vale
// para la línea de cada petición, los errores, los pánicos y lo que escriba net/http, sin que cada sitio se acuerde. Las
// métricas no llevan rutas. El mismo recorte para los errores de Caddy está en deploy/linux/jighub-servidor.sh.
var (
	// /invitacion/{token}, tal cual o escapada dentro de ?volver=. Los espacios y los «.» o «..» que un enlace mal pegado deja
	// antes del token se conservan: lo que se tapa es lo que viene después.
	secretPath = regexp.MustCompile(`(?i)((?:/|%(?:25)*2f)invitacion(?:/|%(?:25)*2f)(?:/|%(?:25)*2f|\s|%(?:25)*(?:20|09|0a|0d)|(?:\.|%(?:25)*2e){1,2}(?:/|%(?:25)*2f))*)[^/?#&\s"'<>\\]+`)
	// La dirección de un fragmento es la llave de los secretos (/fragmentos/{key} y /api/v1/fragments/{key}). Solo se tapan las
	// 22 letras de una dirección: «nuevo» se sigue viendo.
	secretFragment = regexp.MustCompile(`(?i)((?:/|%(?:25)*2f)(?:fragmentos|fragments)(?:/|%(?:25)*2f))[A-Za-z0-9_-]{22}`)
	// ?t=, ?clave=…, ?pase= (el de un sitio web), también escapados. El valor llega hasta el siguiente parámetro: uno escapado puede llevar «%».
	secretQuery = regexp.MustCompile(`(?i)((?:[?&]|%(?:25)*(?:3f|26))(?:t|token|access_token|clave|invitacion|code|state|codigo|user_code|secret|pase)(?:=|%(?:25)*3d))[^&#\s"'<>\\]+`)
)

// Redact devuelve s sin los secretos de sus direcciones ni los de jighub que lleve sueltos (un error que repite lo que
// escribió alguien).
func Redact(s string) string {
	s = secretPath.ReplaceAllString(s, "${1}***")
	s = secretFragment.ReplaceAllString(s, "${1}***")
	return secretos.TaparPropios(secretQuery.ReplaceAllString(s, "${1}***"))
}

// redactAttr tapa un campo del registro. Lo que no es texto (un error, una *url.URL) solo se convierte en texto si hay algo que
// tapar.
func redactAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, Redact(v.String()))
	case slog.KindGroup:
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(redactAttrs(v.Group())...)}
	case slog.KindAny:
		text := fmt.Sprint(v.Any())
		if clean := Redact(text); clean != text {
			return slog.String(a.Key, clean)
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

func redactAttrs(in []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(in))
	for i, a := range in {
		out[i] = redactAttr(a)
	}
	return out
}
