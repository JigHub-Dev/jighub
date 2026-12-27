package vbase

import (
	"fmt"
	"jighub/internal/jigd"
	"time"
)

// Suspect es un cambio al que el verificador mira como posible culpable de un incidente abierto.
type Suspect struct {
	Tx     uint64
	Agent  string
	Motive string
	Task   string
	At     time.Time
	Known  bool
}

// RevertVM es una reversión con su cadena: el cambio, la reversión y, si ya existe, el arreglo.
type RevertVM struct {
	jigd.Revert
	At      time.Time
	FixTx   uint64 // @N que arregla el revertido (enlace `fixes`), 0 si todavía no
	Chain   string
	Reapply string
}

func ScopeTxt(s string) string {
	switch s {
	case "full":
		return "completa"
	case "affected":
		return "solo lo afectado" // idioma: no, lo traducen scopeText e incidentScope
	case "narrow":
		return "estrecha"
	case "receipt":
		return "comprobante guardado" // idioma: no, lo traducen scopeText e incidentScope
	case "unchanged":
		return "árbol ya probado" // idioma: no, lo traducen scopeText e incidentScope
	}
	return s
}

// TestRow es una prueba que falló alguna vez.
type TestRow struct {
	Name     string
	Fails    int
	Flaky    int
	Unstable bool
	Streak   int
	Last     time.Time
}

func FmtDur(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Second:
		return "menos de 1 s" // idioma: no, se traduce al enseñarlo con vadmin.DurIn
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d días", int(d.Hours()/24)) // idioma: no, se traduce al enseñarlo con vadmin.DurIn
}
