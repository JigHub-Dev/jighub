package vbase

type ctxKey int

const (
	keyUser ctxKey = iota
	KeyNonce
	KeyTema
	KeyCerrado
)

// notFoundHead es el título de esa página, que además lleva su dibujo (errorPage).
const NotFoundHead = "No encontramos esa página"

// ctxNotice lleva hasta la plantilla el aviso del mantenimiento.
type CtxNotice struct{}
