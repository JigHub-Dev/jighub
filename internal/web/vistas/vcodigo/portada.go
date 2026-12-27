package vcodigo

import (
	"jighub/internal/onboarding"
	"jighub/internal/web/ui"
)

// PortadaVM es la portada de la nube para quien llega sin sesión: solo ofrece lo que esta instalación hace hoy.
type PortadaVM struct {
	Meta      ui.Meta
	Signup    string            // auth.SignupOpen, SignupInvite o SignupClosed
	Jig       []onboarding.Step // órdenes para usar jig desde la propia máquina; vacío si hoy no funcionan aquí
	CanCreate bool              // cualquiera con cuenta puede abrir proyectos
	Projects  bool              // hay proyectos públicos que explorar
	Terms     string
	Abuse     bool
}
