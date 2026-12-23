package vbase

import (
	"time"
)

// HomeEnv es un entorno en «Acerca de» de la portada.
type HomeEnv struct {
	Name   string
	Tx     uint64 // 0: todavía sin ningún despliegue correcto
	At     time.Time
	Behind int64
	Failed bool // el último intento falló
}
