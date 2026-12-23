package vbase

import (
	"time"
)

// HomeTalk es una discusión fijada o un anuncio reciente en el inicio.
type HomeTalk struct {
	Title, Href string
	Pinned      bool // false: anuncio reciente
	At          time.Time
}
