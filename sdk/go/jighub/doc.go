// Package jighub es el cliente de Go de la API pública de jighub (/api/v1).
//
// Solo usa la biblioteca estándar. Los tipos y los métodos de cada servicio (types_gen.go, services_gen.go) salen de la
// especificación OpenAPI de jighub con `go run ./cmd/sdkgen`; el resto (cliente, errores, paginación) está escrito a mano.
//
//	c := jighub.New("https://hub.example.com", jighub.WithToken(os.Getenv("JIGHUB_TOKEN")))
//	page, err := c.Changes.List(ctx, "acme", "api", &jighub.ChangesListOptions{Limit: 10})
//
// Listas: cada método List devuelve una página (*Page[T]) y ListAll devuelve un iterador (iter.Seq2) que pide las páginas que
// hagan falta. Errores: cualquier respuesta que no sea 2xx es un *Error (errors.As). Un 429 se reintenta solo, esperando lo que
// diga Retry-After. Los POST que crean algo llevan solos una Idempotency-Key (la tuya, con WithHeader) y también se
// repiten una vez tras un corte de red. Las lecturas aceptan WithIfNoneMatch y el cliente puede guardar las respuestas con WithETagCache.
package jighub
