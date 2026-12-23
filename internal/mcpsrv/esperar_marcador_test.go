package mcpsrv

import "testing"

func TestEsperarMarcadorYVersionProgramada(t *testing.T) {
	at5 := `{"name":"produccion","kind":"moving","tx":5,"events":[]}`
	at8 := `{"name":"produccion","kind":"moving","tx":8,"events":[{"tx":8,"reason":"sale la 2"}]}`
	_, s := newWaitFake(map[string][]waitAnswer{"/markers/produccion/history": oks(at5, at8)})
	waitSays(t, s, waitForInput{For: "marker", Tag: "produccion"}, "Cumplido: el marcador pasó de @5 a @8.", "sale la 2")

	_, s = newWaitFake(map[string][]waitAnswer{"/markers/produccion/history": oks(at5)})
	waitSays(t, s, waitForInput{For: "marker", Tag: "produccion", MaxSeconds: 1}, "Todavía no", "since=m:5")

	scheduled := `{"tag":"v2","state":"draft","publish_at":"2026-12-22T11:00:00Z"}`
	published := `{"tag":"v2","state":"published"}`
	_, s = newWaitFake(map[string][]waitAnswer{"/releases/v2": oks(scheduled)})
	waitSays(t, s, waitForInput{For: "release", Tag: "v2", MaxSeconds: 1}, "Todavía no: falta que se publique (programada para 2026-12-22T11:00:00Z)", "Basta con volver")
	_, s = newWaitFake(map[string][]waitAnswer{"/releases/v2": oks(published)})
	waitSays(t, s, waitForInput{For: "release", Tag: "v2"}, "Cumplido")
}
