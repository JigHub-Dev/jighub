package webhooks

import "testing"

func TestPauseCode(t *testing.T) {
	for reason, want := range map[string]string{
		pausedGoneMsg: PausedGone, pausedAddressMsg: PausedAddress, "5 entregas seguidas fallaron.": PausedFailures,
	} {
		if got := pauseCode(reason); got != want {
			t.Errorf("pauseCode(%q) = %q", reason, got)
		}
	}
}

// Lo que se para solo no lo recibe quien pide todo: se marca aparte, como lo demás que es de los miembros.
func TestLasPausasSeMarcanAparte(t *testing.T) {
	for _, typ := range []string{WebhookPaused, PushMirrorPaused} {
		if !KnownType(typ) || !Explicit(typ) || Matches([]string{Wildcard}, typ) || !Matches([]string{Wildcard, typ}, typ) {
			t.Errorf("%s: debe existir y marcarse aparte", typ)
		}
		if !OnlyInFeed(typ) {
			t.Errorf("%s: falta en GET …/events", typ)
		}
	}
}
