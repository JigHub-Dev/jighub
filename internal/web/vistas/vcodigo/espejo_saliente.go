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
}
