package vbase

import (
	"net/url"
	"path"
	"strconv"
	"strings"
)

// replyPickerURL es de dónde pide un cuadro de comentario sus respuestas, con las variables de su conversación: el proyecto, el
// número con que acaba la dirección de la conversación y quién la abrió.
func ReplyPickerURL(projectBase, convBase, author string) string {
	q := url.Values{"en": {strings.TrimPrefix(projectBase, "/")}}
	if n := path.Base(convBase); n != "" {
		if _, err := strconv.ParseUint(n, 10, 32); err == nil {
			q.Set("n", n)
		}
	}
	if author != "" {
		q.Set("autor", author)
	}
	return "/ajustes/respuestas/selector?" + q.Encode()
}
