package vcodigo

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// PushMirrorVM es la pestaña «Envío a git».
type PushMirrorVM struct {
	vbase.ProjectSettingsVM
	Off       string // por qué no se puede enviar (instalación o regla de la organización); vacío si se puede
	Private   bool   // el proyecto no es público
	Enabled   bool
	M         store.ProjectPushMirror
	Paused    bool
	Running   bool
	Pill      string
	PillLabel string
	LastSent  time.Time
	BySSH     bool
	PublicKey string // la clave de despliegue, si el envío va por ssh
	KeyPlace  string
	KeyHref   string
	NextTry   int // minutos hasta que se reintente solo un envío que falló; 0: no hay reintento pendiente
	// Las versiones publicadas sin su etiqueta en el destino, con el porqué; MoreTags son las que no caben.
	SkippedTags []SkippedTag
	MoreTags    int
	// Earlier son las versiones publicadas cuya etiqueta no se pone sola (antes de crear el envío o de que las hubiera).
	Earlier int
}

// SkippedTag es una etiqueta que no se puso.
type SkippedTag struct{ Tag, Why string }
