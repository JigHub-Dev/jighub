package replies_test

import (
	"testing"

	"jighub/internal/replies"
)

func TestFill(t *testing.T) {
	v := replies.Vars{Author: "ana", Me: "beto", Project: "equipo/jig", Number: "7"}
	got := replies.Fill("Hola @{autor}: soy {yo}, de {proyecto}#{numero}. {otra}", v)
	if want := "Hola @ana: soy beto, de equipo/jig#7. {otra}"; got != want {
		t.Fatalf("got %q", got)
	}
	// Sin valor, la variable se queda escrita.
	if got := replies.Fill("{autor} {numero}", replies.Vars{}); got != "{autor} {numero}" {
		t.Fatalf("got %q", got)
	}
}
