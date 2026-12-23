package web

import (
	"fmt"
	"strconv"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/web/vistas/vbase"
)

// Lo que el jig de origen declara de un cambio subido es contenido ajeno: se lee con topes y solo sale como texto.
const (
	declaredMaxZones = 20
	declaredMaxRunes = 300 // por orden
)

// declaredOrigin prepara el apartado «Declarado por el origen» de la ficha; nil si el cambio no se subió con jig.
func declaredOrigin(r jigd.Record, member bool) *vbase.DeclaredOrigin {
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
		return text(c.Command) + " en " + strconv.FormatUint(c.DurationMs, 10) + " ms"
	}
	vm := &vbase.DeclaredOrigin{Project: text(o.ProjectID)}
	add := func(title string, lines ...string) {
		vm.Sections = append(vm.Sections, vbase.DeclaredSection{Title: title, Lines: lines})
	}
	switch {
	case o.Check != nil:
		add("Comprobación", order(*o.Check))
	case r.Omits(jigd.OmittedCheck):
		add("Comprobación", "no publicada")
	default:
		add("Comprobación", "no dicha")
	}
	var zones []string
	for _, z := range o.Zones[:min(len(o.Zones), declaredMaxZones)] {
		zones = append(zones, order(z))
	}
	if more := len(o.Zones) - declaredMaxZones; more > 0 {
		zones = append(zones, fmt.Sprintf("y %d más", more))
	}
	if len(zones) == 0 && r.Omits(jigd.OmittedZones) {
		zones = []string{"no publicadas"}
	}
	if len(zones) > 0 {
		add("Zonas", zones...)
	}
	passed := "no dicho"
	if o.AgentTest != nil {
		passed = "no (falló)"
		if *o.AgentTest {
			passed = "sí (pasó)"
		}
	}
	add("Prueba del agente", passed)
	green := "no dicho"
	switch o.Green {
	case "fast":
		green = "rápido"
	case "full":
		green = "completo"
	}
	add("Verde en el origen", green)
	return vm
}
