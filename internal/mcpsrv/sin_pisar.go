package mcpsrv

// Cambiar sin pisar a otro lo que no tiene marca propia (text_version, base_rev…): la lectura da la versión (`etag`) de lo leído y
// la escritura la manda como If-Match, que la API atiende en PATCH, PUT y DELETE (internal/api/condicional.go). Sin etag se
// escribe como siempre.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ifMatchKey lleva en el contexto la condición de las escrituras de una herramienta; send la pone en la cabecera.
type ifMatchKey struct{}

// ifMatch hace que lo que se escriba con ctx solo entre si lo leído sigue siendo etag; vacío, no pone condición.
func ifMatch(ctx context.Context, etag string) context.Context {
	etag = bareTag(etag)
	if etag == "" {
		return ctx
	}
	return context.WithValue(ctx, ifMatchKey{}, `"`+etag+`"`)
}

// bareTag deja un ETag sin las comillas ni el W/ de una respuesta comprimida.
func bareTag(etag string) string {
	return strings.Trim(strings.TrimPrefix(strings.TrimSpace(etag), "W/"), `"`)
}

// getTagged es get y además devuelve la versión de lo leído, sin comillas. La ruta va sin parámetros: es la que compara la API.
func (s *session) getTagged(ctx context.Context, path string, out any) (string, error) {
	rec, err := s.send(ctx, http.MethodGet, path, nil, 0)
	if err != nil {
		return "", err
	}
	return bareTag(rec.h.Get("ETag")), json.Unmarshal(rec.body.Bytes(), out)
}

// staleError añade a un 412 cómo seguir. reread es la herramienta que vuelve a leerlo.
func staleError(err error, reread string) error {
	var ae *apiError
	if !errors.As(err, &ae) || ae.Status != http.StatusPreconditionFailed {
		return err
	}
	return fmt.Errorf("%w\nLéelo otra vez con %s y repite el cambio sobre lo de ahora, con su etag", err, reread)
}
