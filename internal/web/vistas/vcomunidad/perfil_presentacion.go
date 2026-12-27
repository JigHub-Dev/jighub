package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ProfileEditVM es el editor de la presentación de una cuenta.
type ProfileEditVM struct {
	vbase.Page
	Title      string // nombre de la cuenta
	Handle     string
	Kind       string // person | agent | org
	Unread     bool   // no se pudo leer lo guardado: no se pintan los campos
	Action     string
	Back       string
	Readme     string
	Project    string // org/perfil si el README sale de ese proyecto
	ProjectRef string
	HomeSlug   string
	Options    []vbase.PinOption
	Slots      [community.MaxPins]string // id elegido por posición

	// Estado y enlaces: solo en cuentas de persona o de agente (perfil_completo.go).
	Account     bool
	StatusMsg   string
	StatusAvail string
	StatusUntil time.Time // cero: no vence
	Links       [community.MaxProfileLinks]vbase.LinkSlot

	About       *vbase.OrgAboutVM      // solo en organizaciones: descripción y enlaces (org_pagina.go)
	OrgNav      *vbase.OrgVM           // solo en organizaciones: las secciones de sus ajustes
	Discussions *vbase.OrgDiscChoiceVM // solo en organizaciones, para sus dueños (org_discusiones.go)
	Image       *vbase.OrgImageVM      // solo en organizaciones (org_imagen.go)
	Notice      *vbase.OrgNoticeVM     // solo en organizaciones, para sus dueños (aviso_org.go)
}
