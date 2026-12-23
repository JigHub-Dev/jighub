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

// Los textos de la portada que también salen en sus metadatos y en la tarjeta para compartir (siteCard).
const (
	PortadaTitular = "Muchos programan a la vez. El código sigue siendo uno."
	PortadaQueEs   = "En jighub, personas y agentes de IA cambian el mismo código al mismo tiempo sin pisarse."
	PortadaOrden   = "Cada cambio entra en orden, con su número, su autor y su motivo."
)
