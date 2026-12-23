package mcpsrv

import "testing"

func TestEsperarLlevada(t *testing.T) {
	waiting := `{"proposal":2,"merged_tx":5,"requests":[{"trunk":"v1","state":"waiting"}]}`
	done := `{"proposal":2,"merged_tx":5,"requests":[{"trunk":"v1","state":"done","as":9}]}`
	_, s := newWaitFake(map[string][]waitAnswer{"/proposals/2/backports": oks(waiting, done)})
	waitSays(t, s, waitForInput{For: "backport", Number: 2}, "Cumplido: llegó a v1 (@9).")

	failed := `{"proposal":2,"merged_tx":5,"requests":[{"trunk":"v1","state":"failed","reason":"choca"}]}`
	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2/backports": oks(failed)})
	waitSays(t, s, waitForInput{For: "backport", Number: 2}, "No se cumplirá: no entró en v1", "choca")

	open := `{"proposal":2,"requests":[{"trunk":"v1","state":"waiting"}]}`
	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2/backports": oks(open), "/proposals/2": oks(`{"number":2,"state":"closed"}`)})
	waitSays(t, s, waitForInput{For: "backport", Number: 2}, "No se cumplirá: la propuesta se cerró sin unir")
}

// Sin unir y atascada, no se espera: con el motivo de la espera de propuesta.
func TestEsperarLlevadaDeUnaAtascada(t *testing.T) {
	open := `{"proposal":2,"requests":[{"trunk":"v1","state":"waiting"}]}`
	answers := func(missing string) map[string][]waitAnswer {
		return map[string][]waitAnswer{"/proposals/2/backports": oks(open), "/proposals/2": oks(`{"number":2,"state":"open","version":1}`),
			"/proposals/2/missing": oks(missing), "/proposals/2/verdicts": oks(`{"verdicts":[]}`)}
	}
	_, s := newWaitFake(answers(`{"items":[{"key":"applies","state":"blocked","title":"Choca con el tronco"}]}`))
	waitSays(t, s, waitForInput{For: "backport", Number: 2}, "No se cumplirá: la propuesta no puede entrar así; está bloqueada.", "reason=conflict", "Choca con el tronco")
	_, s = newWaitFake(answers(`{"items":[{"key":"checks","state":"pending","title":"Comprobaciones"}]}`))
	waitSays(t, s, waitForInput{For: "backport", Number: 2, MaxSeconds: 1}, "Todavía no: falta que la propuesta entre en principal")
}
