package vbase

import (
	"time"
)

// ProjectNoticeVM es el anuncio en la presentación del proyecto.
type ProjectNoticeVM struct {
	Text  string // el que está a la vista; vacío si no hay
	Until time.Time
}
