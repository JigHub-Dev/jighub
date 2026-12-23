package vrevision

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// StallVM es la pantalla.
type StallVM struct {
	PS      vbase.ProjectSettingsVM
	Fields  []StallField
	Alerts  []store.StallAlert
	Checked string // cuándo se miró por última vez; vacío: todavía no
	Alert   string
}

// StallField es un umbral: lo guardado (o lo escrito), su margen y el de fábrica.
type StallField struct {
	Name, Label, Value, Help string
	Max                      int
}
