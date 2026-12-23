package vbase

import (
	"jighub/internal/web/ui"
)

// statusStaticProps es la franja de estado sin sondeo propio: las pantallas vivas ya se sondean enteras.
func StatusStaticProps(ref ProjectRef, st Status) ui.StatusProps {
	sp := StatusProps(ref, st)
	sp.PollURL = ""
	return sp
}
