package api

// Que los demás no empeoren un rojo: quien pregunta si puede entrar (`land-status`) o acaba de escribir oye que el tronco está
// en rojo, quién lo está arreglando y si toca lo mismo que los sospechosos. No frena: jig deja entrar y jighub no decide por él.

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/store"
)

const (
	redTestsMax = 10
	// redSuspectsMax es cuántos sospechosos se miran para cruzar sus archivos con las rutas preguntadas.
	redSuspectsMax = 20
)

var lineRange = regexp.MustCompile(`:\d+(-\d+)?$`)

type trunkRedJSON struct {
	Incident  int64     `json:"incident"`
	OpenedAt  time.Time `json:"opened_at"`
	LastGreen uint64    `json:"last_green"`
	// Owner falta si nadie lo ha tomado.
	Owner *incidentOwnerJSON `json:"owner"`
	// Tests y Suspects: las primeras pruebas que fallan (dato ajeno) y los @N de los que se sospecha.
	Tests    []string `json:"tests"`
	Suspects []uint64 `json:"suspects"`
	// Overlap son las rutas preguntadas que también tocó algún sospechoso.
	Overlap []string `json:"overlap,omitempty"`
	// Advice es qué hacer, escrito por jighub.
	Advice string `json:"advice"`
}

// trunkRed dice el rojo del tronco principal visto por c; nil sin incidente. unknown: jig no contestó y no se sabe.
func (a *API) trunkRed(ctx context.Context, c caller, p store.Project, paths []string) (red *trunkRedJSON, unknown bool) {
	if a.t.JD == nil || p.JigdUnlinkedName != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, writeNoticesWait)
	defer cancel()
	v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		slog.WarnContext(ctx, "tronco en rojo: no se pudo preguntar a jig", "proyecto", p.ID, "error", err)
		return nil, true
	}
	in := v.Incident
	if in == nil {
		return nil, false
	}
	red = &trunkRedJSON{Incident: in.ID, OpenedAt: time.UnixMilli(in.OpenedMs).UTC(), LastGreen: in.Green,
		Tests: append([]string{}, in.Tests[:min(len(in.Tests), redTestsMax)]...), Suspects: append([]uint64{}, in.Suspects...)}
	owners, err := a.d.Q.ListIncidentOwners(ctx, p.ID)
	if err != nil {
		slog.WarnContext(ctx, "tronco en rojo: sin el dueño del incidente", "proyecto", p.ID, "error", err)
		return nil, true
	}
	for _, o := range owners {
		if o.IncidentID == in.ID {
			red.Owner = incidentOwner(o.Handle, o.DisplayName, o.Agent, o.ClaimedAt.Time, o.RenewedAt.Time, true)
		}
	}
	red.Overlap = a.redOverlap(ctx, p, in.Suspects, paths)
	red.Advice = redAdvice(red, c.actor.Handle)
	return red, false
}

// redOverlap son las rutas de paths (archivos o carpetas, quizá con líneas) que tocó algún sospechoso.
func (a *API) redOverlap(ctx context.Context, p store.Project, suspects []uint64, paths []string) []string {
	if len(paths) == 0 || len(suspects) == 0 {
		return nil
	}
	txs := make([]int64, 0, redSuspectsMax)
	for _, tx := range suspects[:min(len(suspects), redSuspectsMax)] {
		txs = append(txs, int64(tx))
	}
	touched, err := a.d.Q.ResumeTouched(ctx, store.ResumeTouchedParams{ProjectID: p.ID, Txs: txs})
	if err != nil {
		slog.WarnContext(ctx, "tronco en rojo: sin las rutas de los sospechosos", "proyecto", p.ID, "error", err)
		return nil
	}
	return pathsTouched(paths, touched)
}

func pathsTouched(asked, touched []string) []string {
	var out []string
	for _, q := range asked {
		want := strings.TrimSuffix(lineRange.ReplaceAllString(q, ""), "/")
		for _, t := range touched {
			if want != "" && (t == want || strings.HasPrefix(t, want+"/")) {
				out = append(out, q)
				break
			}
		}
	}
	return out
}

// redAdvice es qué hacer según quién lo tiene. caller es quien pregunta.
func redAdvice(red *trunkRedJSON, caller string) string {
	n := strconv.FormatInt(red.Incident, 10)
	s := "El tronco está en rojo (incidente #" + n + ")."
	switch o := red.Owner; {
	case o == nil:
		s += " Nadie se está ocupando: si vas a arreglarlo, toma antes el incidente; si no, sigue con lo tuyo."
	case o.Stale:
		s += " Lo tomó @" + o.Handle + " pero no da señales: puedes relevarlo tomando el incidente."
	case o.Handle == caller:
		s += " Lo tiene tu cuenta: renueva la toma o escribe una nota con lo que vas viendo."
		if o.Agent != "" {
			s += " Lo tomó el agente " + o.Agent + ": si no eres tú, no lo arregles a la vez."
		}
	default:
		s += " Lo está arreglando @" + o.Handle + ": no lo arregles tú."
	}
	if len(red.Overlap) > 0 {
		s += " Ojo: tocas lo mismo que los sospechosos; si puede esperar, espera al verde."
	}
	return s
}
