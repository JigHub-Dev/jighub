package vbase

import (
	"jighub/internal/fijados"
)

// PinVM es la tarjeta del comentario fijado.
type PinVM struct {
	Pin  fijados.Pin
	HTML string
	Base string
}
