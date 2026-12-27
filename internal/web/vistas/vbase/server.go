package vbase

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

type ctxKey int

const (
	keyUser ctxKey = iota
	KeyNonce
	KeyTema
	KeyCerrado
)

// notFoundHead es el título de esa página, que además lleva su dibujo (errorPage). Se compara con Dice, en los dos idiomas.
var NotFoundHead = textos.ProyectoVariosNoEncontramosPagina.En(idioma.ES)

// ctxNotice lleva hasta la plantilla el aviso del mantenimiento.
type CtxNotice struct{}
