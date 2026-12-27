package parte

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/idioma"
)

// Los ratos sin señales: desde el principio del periodo, entre señales y hasta el final; cada uno dice qué frenaba entonces.
func TestSilencios(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 23, h, m, 0, 0, time.UTC) }
	b := &tlBuild{per: Period{Since: at(0, 0), Until: at(8, 0)}}
	b.signal(at(2, 10))
	b.signal(at(0, 10)) // en desorden
	b.signal(at(5, 40))
	b.signal(at(5, 50))
	b.signal(at(23, 0)) // fuera del periodo
	b.lasting(Moment{At: at(3, 0), Until: at(4, 0), Kind: MomentFreeze, Project: "acme/web", Text: "congelación"}, "proyecto congelado")
	b.stop(at(7, 0), "acme/web", "lo frenó el presupuesto de tokens", "")

	out, omitted := b.finish(idioma.Con(context.Background(), "es"), true)
	var quiet []string
	for _, m := range out {
		if m.Kind == MomentSilence {
			quiet = append(quiet, m.Text)
		}
	}
	want := []string{
		"sin señales de 00:10 a 02:10 UTC (2 h). No se ve ningún freno en ese rato.",
		"sin señales de 02:10 a 05:40 UTC (3 h 30 min). En ese rato: proyecto congelado (acme/web).",
		"sin señales de 05:50 a 08:00 UTC (2 h 10 min). En ese rato: lo frenó el presupuesto de tokens (acme/web).",
	}
	if omitted != 0 || strings.Join(quiet, "\n") != strings.Join(want, "\n") {
		t.Errorf("huecos (%d fuera):\n%s", omitted, strings.Join(quiet, "\n"))
	}
	for i := 1; i < len(out); i++ {
		if out[i].At.Before(out[i-1].At) {
			t.Errorf("fuera de orden: %v tras %v", out[i].At, out[i-1].At)
		}
	}
	// Sin ningún proyecto mirado no hay con qué decir que hubo silencio.
	if out, _ := (&tlBuild{per: b.per}).finish(idioma.Con(context.Background(), "es"), false); len(out) != 0 {
		t.Errorf("sin proyectos: %v", out)
	}
	if got := tlDur(idioma.Con(context.Background(), "es"), 26*time.Hour); got != "1 d 2 h" {
		t.Errorf("tlDur: %s", got)
	}
}
