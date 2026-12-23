package secciones_test

import (
	"testing"

	"jighub/internal/secciones"
	"jighub/internal/store"
)

func TestSoloLecturaPorRuta(t *testing.T) {
	p := store.Project{DiscussionsOn: true, DiscussionsReadOnly: true, WikiReadOnly: true}
	const api = "/api/v1/projects/{org}/{project}"
	for _, c := range []struct {
		method, pattern string
		ss              []secciones.Section
		locked          bool
	}{
		{"GET", "GET /{org}/{proj}/wiki", secciones.Web("GET /{org}/{proj}/wiki"), false},
		{"POST", "POST /{org}/{proj}/wiki", secciones.Web("POST /{org}/{proj}/wiki"), true},
		{"POST", "POST /{org}/{proj}/discusiones/{n}/comentarios", secciones.Web("POST /{org}/{proj}/discusiones/{n}/comentarios"), true},
		{"POST", "POST /{org}/{proj}/discusiones/{n}/suscripcion", secciones.Web("POST /{org}/{proj}/discusiones/{n}/suscripcion"), false},
		{"POST", "POST /{org}/{proj}/issues", secciones.Web("POST /{org}/{proj}/issues"), false},
		{"POST", "POST /{org}/{proj}/discusiones-leidas", secciones.Web("POST /{org}/{proj}/discusiones-leidas"), false},
		{"POST", "POST " + api + "/discussions/visit-all", secciones.API("POST " + api + "/discussions/visit-all"), false},
		{"POST", "POST " + api + "/discussions/{number}/visit", secciones.API("POST " + api + "/discussions/{number}/visit"), false},
		{"PATCH", "PATCH " + api + "/wiki/pages/{slug}", secciones.API("PATCH " + api + "/wiki/pages/{slug}"), true},
		{"PUT", "PUT " + api + "/discussions/{number}/subscription", secciones.API("PUT " + api + "/discussions/{number}/subscription"), false},
		{"PUT", "PUT " + api + "/discussions/{number}/vote", secciones.API("PUT " + api + "/discussions/{number}/vote"), true},
	} {
		if _, got := secciones.Locked(p, c.ss, c.method, c.pattern); got != c.locked {
			t.Errorf("Locked(%s) = %v, se esperaba %v", c.pattern, got, c.locked)
		}
	}
	// Apagada manda el apagado; encendida sin marca, se escribe.
	if secciones.ReadOnly(store.Project{WikiOff: true, WikiReadOnly: true}, secciones.Wiki) || secciones.ReadOnly(store.Project{DiscussionsOn: true}, secciones.Discussions) {
		t.Error("ni apagada ni sin marca cuentan como solo lectura")
	}
}
