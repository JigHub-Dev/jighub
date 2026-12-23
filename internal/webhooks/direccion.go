package webhooks

import (
	"net/url"
	"slices"
	"strings"
)

// La dirección de un webhook es un secreto: en Slack, Discord y los flujos de Teams, quien la tiene puede publicar en el canal.
// Se escribe y no se vuelve a enseñar: la API y la web dan MaskURL, y lo que devuelva el destino se guarda sin ella.

const hidden = "…"

// MaskURL es la dirección tal como se enseña: el esquema y la máquina. La ruta y la consulta van tapadas.
func MaskURL(raw string) string {
	if raw == "" { // no se pudo descifrar (opened): se enseña vacía, no como una dirección tapada
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return hidden
	}
	shown := u.Scheme + "://" + u.Host
	if (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.User == nil {
		return shown + u.Path
	}
	return shown + "/" + hidden
}

// redact quita de un texto ajeno (la respuesta del destino, un error de red) la dirección y sus trozos secretos.
func redact(text, raw string) string {
	if MaskURL(raw) == raw { // sin ruta ni consulta no hay secreto que tapar
		return text
	}
	u, err := url.Parse(raw)
	if err != nil {
		return strings.ReplaceAll(text, raw, hidden)
	}
	needles := []string{raw, u.String()}
	add := func(min int, values ...string) {
		for _, v := range values {
			if len(v) >= min {
				needles = append(needles, v)
			}
		}
	}
	add(8, u.RequestURI(), u.EscapedPath(), u.Path, u.RawQuery)
	add(12, strings.Split(u.Path, "/")...) // los tokens de Slack, Discord y Teams son trozos largos
	add(12, strings.Split(u.EscapedPath(), "/")...)
	for _, values := range u.Query() {
		for _, v := range values {
			add(8, v, url.QueryEscape(v))
		}
	}
	slices.SortStableFunc(needles, func(a, b string) int { return len(b) - len(a) }) // lo largo primero
	for _, n := range needles {
		if n != "" {
			text = strings.ReplaceAll(text, n, hidden)
		}
	}
	return text
}
