package subidas

import (
	"mime"
	"net/http"
)

// OnlyType dice si la petición declara exactamente un Content-Type y su tipo de medio es want. Lo que no, se rechaza antes
// de leer: quien envía no elige cómo se lee.
func OnlyType(r *http.Request, want string) bool {
	values := r.Header.Values("Content-Type")
	if len(values) != 1 {
		return false
	}
	got, _, err := mime.ParseMediaType(values[0])
	return err == nil && got == want
}
