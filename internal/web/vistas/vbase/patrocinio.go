package vbase

import (
	"time"
)

// SupporterVM es quien aparece en la lista pública.
type SupporterVM struct {
	Handle string
	Name   string
	Tier   string
	Since  time.Time
}

// SponsorListVM es la lista pública de patrocinadores de una página.
type SponsorListVM struct {
	Named     []SupporterVM
	Anonymous int
	Total     int
}

// SponsorBoxVM es lo que un perfil o una portada muestra del patrocinio: el botón y, en perfiles, la lista pública.
type SponsorBoxVM struct {
	Href  string
	Label string
	List  SponsorListVM
}
