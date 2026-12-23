package vcodigo

import (
	"jighub/internal/claves"
	"jighub/internal/web/vistas/vbase"
)

// ClaveStopVM es el aviso de claves con el formulario que lo pidió, para repetirlo confirmando.
type ClaveStopVM struct {
	Page                         vbase.Page
	Stop                         *claves.Stop
	Title, Action, Back, Secrets string
	Hidden                       []FormField
	Token                        bool // el formulario llevaba un token: no se devuelve a la página, se pide otra vez
}

type FormField struct{ Name, Value string }
