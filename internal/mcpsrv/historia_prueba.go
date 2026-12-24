package mcpsrv

// test_history: la historia de una prueba (internal/api/historia_prueba.go).

import (
	"context"
	"net/url"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

type testHistoryInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Test    string `json:"test" jsonschema:"la prueba: paquete::nombre o solo el nombre, como la da why_red o flaky_tests"`
	textInput
}

func (s *session) testHistory(ctx context.Context, in testHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	type sighting struct {
		RunID uint64    `json:"run_id"`
		Tip   uint64    `json:"tip"`
		At    time.Time `json:"at"`
	}
	var out struct {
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
			Red     int       `json:"red"`
			Known   int       `json:"known"`
			Named   int       `json:"named"`
			Retried int       `json:"retried"`
			First   *sighting `json:"first"`
			Last    *sighting `json:"last"`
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
			ID   int64  `json:"id"`
			Open bool   `json:"open"`
			URL  string `json:"url"`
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
	if err := s.get(ctx, base+"/verification/test-history?test="+url.QueryEscape(in.Test), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch out.Status {
	case "failing":
		t.line("FALLA ahora.")
	case "red_since_green":
		t.line("Falló en una corrida roja desde el último verde, pero no en la más nueva.")
	case "not_seen_red":
		t.line("Nada rojo ahora la nombra.")
	default:
		t.line("Nada de lo que jig guarda la nombra: no quiere decir que no haya fallado nunca.")
	}
	if out.Since != 0 {
		t.line("El fallo puede venir desde @%d.", out.Since)
	}
	if out.Last != nil {
		t.line("Última vez que jig la vio fallar: %s.", day(*out.Last))
	}
	if c := out.Counts; c != nil {
		extra := ""
		if c.Unstable {
			extra = ", inestable"
		}
		t.line("Según jig: fallos %d, pasó al reintentar %d, rojas seguidas %d%s.", c.Fails, c.FlakyPasses, c.Consecutive, extra)
	}
	if r := out.RedRuns; r.Red > 0 {
		t.line("Corridas rojas desde el último verde: %d; la nombran %d de las %d que jig deja ver, %d pasando al reintentar.", r.Red, r.Named, r.Known, r.Retried)
		if r.First != nil && r.Last != nil {
			t.line("Primera: corrida %d en @%d, %s. Última: corrida %d en @%d, %s.", r.First.RunID, r.First.Tip, day(r.First.At), r.Last.RunID, r.Last.Tip, day(r.Last.At))
		}
	}
	if len(out.Retries) > 0 {
		t.line("Rondas en que falló y pasó al repetir: %d, la última en @%d, %s.", len(out.Retries), out.Retries[0].Tip, day(out.Retries[0].At))
	}
	for _, in := range out.Incidents {
		t.inProject(in.URL)
		state := "cerrado"
		if in.Open {
			state = "abierto"
		}
		t.line("Incidente #%d, %s.", in.ID, state)
	}
	for _, h := range out.Held {
		red := ""
		if h.StillRed {
			red = ", sigue en rojo"
		}
		if back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, func(s string) string { return t.inline(s, 200) }); back != "" {
			t.line("Sospecha sobre @%d%s: %s.", h.Tx, red, back)
		} else {
			t.line("Sospecha sin revertir sobre @%d%s.", h.Tx, red)
		}
	}
	switch {
	case out.Claim != nil:
		t.line("La tiene @%s (incidente #%d): habla antes de arreglarla tú.", t.inline(out.Claim.Handle, 80), out.Claim.IncidentID)
	case len(out.Incidents) > 0 && out.Incidents[0].Open:
		t.line("El incidente abierto no tiene dueño: tómalo con update_incident si vas a arreglarla.")
	}
	if len(out.Matches)+len(out.Reverts)+len(out.Repairs) > 0 || out.File != "" {
		t.open()
		if len(out.Matches) > 0 {
			t.line("Nombres en jig: %s", t.inline(strings.Join(out.Matches, ", "), 600))
		}
		if out.File != "" {
			t.line("En %s:%d", t.path(out.File), out.Line)
		}
		for _, r := range out.Repairs {
			who := "sin tomar"
			if r.ClaimedBy != "" {
				who = "tomado por " + t.inline(r.ClaimedBy, 80)
			}
			t.line("Aviso de reparación %s: %s.", t.inline(r.ID, 40), who)
		}
		for _, r := range out.Reverts {
			t.line("Revertido @%d (con @%d), de %s: %s", r.Tx, r.RevertTx, t.inline(r.Agent, 80), t.inline(r.Motive, 200))
		}
		t.close()
	}
	for _, l := range out.Limits {
		t.line("%s", l)
	}
	return t.finish(), nil
}
