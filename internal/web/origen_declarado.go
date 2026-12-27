package web

import (
	"context"
	"strconv"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Lo que el jig de origen declara de un cambio subido es contenido ajeno: se lee con topes y solo sale como texto.
const (
	declaredMaxZones = 20
	declaredMaxRunes = 300 // por orden
)

// declaredOrigin prepara el apartado «Declarado por el origen» de la ficha; nil si el cambio no se subió con jig.
func declaredOrigin(ctx context.Context, r jigd.Record, member bool) *vbase.DeclaredOrigin {
	o := r.DeclaredOrigin
	if o == nil {
		return nil
	}
	text := func(s string) string {
		if !member {
			s = mensaje.SinCorreos(s)
		}
		return clipTitle(s, declaredMaxRunes)
	}
	order := func(c jigd.DeclaredCheck) string {
		return textos.IssuesNOrdenEnMs.T(ctx, text(c.Command), strconv.FormatUint(c.DurationMs, 10))
	}
	vm := &vbase.DeclaredOrigin{Project: text(o.ProjectID)}
	add := func(title string, lines ...string) {
		vm.Sections = append(vm.Sections, vbase.DeclaredSection{Title: title, Lines: lines})
	}
	switch {
	case o.Check != nil:
		add(textos.IssuesNComprobacion.T(ctx), order(*o.Check))
	case r.Omits(jigd.OmittedCheck):
		add(textos.IssuesNComprobacion.T(ctx), textos.IssuesNNoPublicada.T(ctx))
	default:
		add(textos.IssuesNComprobacion.T(ctx), textos.IssuesNNoDicha.T(ctx))
	}
	var zones []string
	for _, z := range o.Zones[:min(len(o.Zones), declaredMaxZones)] {
		zones = append(zones, order(z))
	}
	if more := len(o.Zones) - declaredMaxZones; more > 0 {
		zones = append(zones, textos.IssuesNYMas.T(ctx, more))
	}
	if len(zones) == 0 && r.Omits(jigd.OmittedZones) {
		zones = []string{textos.IssuesNNoPublicadas.T(ctx)}
	}
	if len(zones) > 0 {
		add(textos.IssuesNZonas.T(ctx), zones...)
	}
	passed := textos.IssuesNNoDicho.T(ctx)
	if o.AgentTest != nil {
		passed = textos.IssuesNNoFallo.T(ctx)
		if *o.AgentTest {
			passed = textos.IssuesNSiPaso.T(ctx)
		}
	}
	add(textos.IssuesNPruebaAgente.T(ctx), passed)
	green := textos.IssuesNNoDicho.T(ctx)
	switch o.Green {
	case "fast":
		green = textos.IssuesNRapido.T(ctx)
	case "full":
		green = textos.IssuesNCompleto.T(ctx)
	}
	add(textos.IssuesNVerdeOrigen.T(ctx), green)
	return vm
}
