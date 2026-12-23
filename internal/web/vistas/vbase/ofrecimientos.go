package vbase

import (
	"jighub/internal/community"
)

// HelpOffersVM es la página: a quien mantiene, el interruptor y la lista; a los demás, el formulario o lo que ya ofreció.
type HelpOffersVM struct {
	Page      Page
	Ref       ProjectRef
	Wanted    bool
	Archived  bool
	CanList   bool
	CanDecide bool // aceptar o rechazar: una persona que mantiene
	CanOffer  bool
	Offers    []community.HelpOffer
	Mine      *community.HelpOffer
}
