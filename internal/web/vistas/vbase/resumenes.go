package vbase

import (
	"jighub/internal/resumen"
)

// SummaryVM es la tarjeta del resumen; nil: no hay nada que enseñar.
type SummaryVM struct {
	Base      string
	Summary   *resumen.Summary
	HTML      string
	Requested bool
	CanAsk    bool
	CanDelete bool
}
