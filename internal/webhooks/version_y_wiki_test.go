package webhooks_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/hechos"
	"jighub/internal/webhooks"
)

// Crear y editar en la wiki se puede esperar en GET …/events: solo miembros, y fuera de la actividad de la web.
func TestLaWikiSeEsperaSinSalirEnLaActividad(t *testing.T) {
	for _, kind := range []string{webhooks.WikiCreated, webhooks.WikiEdited} {
		if !slices.Contains(webhooks.FeedKinds(true), kind) || slices.Contains(webhooks.FeedKinds(false), kind) {
			t.Fatalf("%s: solo miembros", kind)
		}
		if !webhooks.OnlyInFeed(kind) || !slices.Contains(webhooks.FeedOnlyKinds(), kind) {
			t.Fatalf("%s: falta en lo que solo anota el puente", kind)
		}
		if slices.Contains(hechos.Kinds, kind) {
			t.Fatalf("%s no va en la actividad de la web", kind)
		}
		if strings.HasPrefix(hechos.Title(kind, nil), "wiki.") {
			t.Fatalf("%s sin frase", kind)
		}
	}
}
