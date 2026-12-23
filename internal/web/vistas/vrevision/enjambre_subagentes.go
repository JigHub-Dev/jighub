package vrevision

import (
	"time"
)

// SubDone es un subagente que ya terminó (`child_finished`): quién lo lanzó, cuánto duró y qué dejó.
type SubDone struct {
	Agent    string
	By       string // el agente que lo lanzó o, si jig no lo sabe, la carpeta del padre
	What     string // la subtarea o, sin ella, la tarea
	Length   string
	At       time.Time
	Entered  []uint64
	Unlanded int // archivos que se quedaron sin entrar
}
