package webhooks

import (
	"testing"

	"jighub/internal/store"
)

// Lo que cuenta como redirigir: que salga más u otra cosa. Quitar eventos o estrechar el filtro, no.
func TestLoQueEnsanchaUnWebhook(t *testing.T) {
	old := store.Webhook{Format: "json", Events: []string{IssueOpened, IssueClosed}, Labels: []string{"Fallo"}, Paths: []string{"docs/"}}
	same := Input{Format: "json", Events: []string{IssueClosed, IssueOpened}, Labels: []string{"fallo"}, Paths: []string{"docs/"}}
	if widens(old, same) {
		t.Fatal("lo mismo en otro orden no ensancha")
	}
	narrower := same
	narrower.Events = []string{IssueOpened}
	if widens(old, narrower) {
		t.Fatal("quitar un evento no ensancha")
	}
	for name, change := range map[string]func(*Input){
		"evento nuevo":  func(in *Input) { in.Events = []string{IssueOpened, LandCreated} },
		"comodín":       func(in *Input) { in.Events = []string{Wildcard} },
		"sin etiquetas": func(in *Input) { in.Labels = nil },
		"otra etiqueta": func(in *Input) { in.Labels = []string{"Fallo", "otra"} },
		"sin rutas":     func(in *Input) { in.Paths = nil },
		"otra ruta":     func(in *Input) { in.Paths = []string{"docs/", "internal/"} },
		"formato":       func(in *Input) { in.Format = "slack" },
		"plantilla":     func(in *Input) { in.Template = `{"t":"{{type}}"}` },
	} {
		in := same
		change(&in)
		if !widens(old, in) {
			t.Errorf("%s: ensancha", name)
		}
	}
}
