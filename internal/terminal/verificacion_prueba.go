package terminal

// jh verificacion prueba: la historia de una prueba (internal/api/historia_prueba.go). Los nombres y los motivos son de otra
// persona o del código probado y salen en una sola línea.

import (
	"jighub/internal/enclaro"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ordenVerificacionPrueba = orden{ruta: "verificacion prueba", args: "<org/proyecto> <prueba>", n: 2, hacer: (*peticion).verificacionPrueba,
	ayuda: "La historia de una prueba: si falla ahora, desde qué @N, las reversiones que causó, quién la tiene tomada y lo que jig no guarda."}

type avistamientoPrueba struct {
	RunID uint64    `json:"run_id"`
	From  uint64    `json:"from"`
	Tip   uint64    `json:"tip"`
	At    time.Time `json:"at"`
}

type historiaDePrueba struct {
	Test    string   `json:"test"`
	Status  string   `json:"status"`
	Matches []string `json:"matches"`
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Counts  *struct {
		Fails       int  `json:"fails"`
		FlakyPasses int  `json:"flaky_passes"`
		Consecutive int  `json:"consecutive"`
		Unstable    bool `json:"unstable"`
	} `json:"counts"`
	Last    *time.Time `json:"last_failed_at"`
	Since   uint64     `json:"since_tx"`
	RedRuns struct {
		Red     int                 `json:"red"`
		Known   int                 `json:"known"`
		Named   int                 `json:"named"`
		Retried int                 `json:"retried"`
		First   *avistamientoPrueba `json:"first"`
		Last    *avistamientoPrueba `json:"last"`
	} `json:"red_runs"`
	Retries []struct {
		Tip uint64    `json:"tip"`
		At  time.Time `json:"at"`
	} `json:"retries"`
	Reverts []struct {
		Tx       uint64 `json:"tx"`
		RevertTx uint64 `json:"revert_tx"`
		Agent    string `json:"agent"`
		Motive   string `json:"motive"`
	} `json:"reverts"`
	Incidents []struct {
		ID   int64 `json:"id"`
		Open bool  `json:"open"`
	} `json:"incidents"`
	Held []struct {
		Tx       uint64 `json:"tx"`
		StillRed bool   `json:"still_red"`
		// Solo en lo revertido que volvió en parte.
		RevertedBy uint64   `json:"reverted_by"`
		BackBy     uint64   `json:"back_by"`
		BackPaths  []string `json:"back_paths"`
	} `json:"held"`
	Claim *struct {
		IncidentID int64  `json:"incident_id"`
		Handle     string `json:"handle"`
	} `json:"claim"`
	Repairs []struct {
		ID        string `json:"id"`
		ClaimedBy string `json:"claimed_by"`
	} `json:"repairs"`
	Limits []string `json:"limits"`
}

// estadoPrueba dice en una frase el `status` de la API.
func estadoPrueba(s string) string {
	switch s {
	case "failing":
		return "Falla ahora."
	case "red_since_green":
		return "Falló en una corrida roja desde el último verde, pero no en la más nueva."
	case "not_seen_red":
		return "Nada rojo ahora la nombra."
	}
	return "Nada de lo que jig guarda la nombra."
}

func (p *peticion) verificacionPrueba() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	name := p.args[1]
	return leer(p, base+"/verification/test-history", url.Values{"test": {name}}, func(x historiaDePrueba) {
		p.di("%s", linea(x.Test))
		p.di("%s", estadoPrueba(x.Status))
		if len(x.Matches) > 1 {
			p.di("Casa con varias: %s", linea(strings.Join(x.Matches, ", ")))
		}
		if x.File != "" {
			p.di("En %s:%d", linea(x.File), x.Line)
		}
		if x.Since != 0 {
			p.di("El fallo puede venir desde @%d.", x.Since)
		}
		if x.Last != nil {
			p.di("Última vez que jig la vio fallar: %s", fecha(*x.Last))
		}
		if c := x.Counts; c != nil {
			marca := ""
			if c.Unstable {
				marca = "(inestable)"
			}
			p.di("Según jig: %s", partes("fallos "+strconv.Itoa(c.Fails), p.tr("pasó al reintentar ")+strconv.Itoa(c.FlakyPasses), "rojas seguidas "+strconv.Itoa(c.Consecutive), marca))
		}
		if r := x.RedRuns; r.Red > 0 {
			p.di("Corridas rojas desde el último verde: %d; la nombran %d de las %d que jig deja ver, %d pasando al reintentar.", r.Red, r.Named, r.Known, r.Retried)
			if r.First != nil && r.Last != nil {
				p.di("  Primera: corrida %d en @%d, %s. Última: corrida %d en @%d, %s.", r.First.RunID, r.First.Tip, fecha(r.First.At), r.Last.RunID, r.Last.Tip, fecha(r.Last.At))
			}
		}
		if len(x.Retries) > 0 {
			p.di("Rondas en que falló y pasó al repetir: %d, la última en @%d, %s.", len(x.Retries), x.Retries[0].Tip, fecha(x.Retries[0].At))
		}
		if x.Claim != nil {
			p.di("La tiene %s (incidente #%d).", arroba(x.Claim.Handle), x.Claim.IncidentID)
		}
		for _, r := range x.Repairs {
			quien := p.tr("sin tomar")
			if r.ClaimedBy != "" {
				quien = p.tr("tomado por ") + arroba(r.ClaimedBy)
			}
			p.di("Aviso de reparación %s: %s.", linea(r.ID), quien)
		}
		if len(x.Reverts) > 0 {
			p.di("\nRevertidos por ella:")
			for _, r := range x.Reverts {
				p.di("  %s", partes("@"+n10(r.RevertTx)+" deshizo @"+n10(r.Tx), arroba(r.Agent), p.motivoCorto(r.Motive)))
			}
		}
		for _, in := range x.Incidents {
			estado := "cerrado"
			if in.Open {
				estado = "abierto"
			}
			p.di("Incidente #%d, %s.", in.ID, estado)
		}
		for _, h := range x.Held {
			roja := ""
			if h.StillRed {
				roja = p.tr(", sigue en rojo")
			}
			if back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, linea); back != "" {
				p.di("Sospecha sobre @%d%s: %s.", h.Tx, roja, back)
			} else {
				p.di("Sospecha sin revertir sobre @%d%s.", h.Tx, roja)
			}
		}
		p.di("")
		for _, l := range x.Limits {
			p.di("%s", linea(l))
		}
	})
}
