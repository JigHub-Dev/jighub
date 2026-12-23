package main

import "testing"

func TestParseTopes(t *testing.T) {
	change, confirm, err := parseTopes([]string{"visibilidad", "internal", "--cerrar"})
	if err != nil || !confirm || change.MaxVisibility == nil || *change.MaxVisibility != "internal" || change.PrivateMode != nil {
		t.Fatalf("%+v %v %v", change, confirm, err)
	}
	if change, _, err = parseTopes([]string{"privado", "no"}); err != nil || change.PrivateMode == nil || *change.PrivateMode {
		t.Fatalf("%+v %v", change, err)
	}
	for _, args := range [][]string{{"visibilidad"}, {"visibilidad", "todo"}, {"privado", "quizá"}, {"dias-token", "91"}, {"dias-token", "x"}, {"otro", "1"}} {
		if _, _, err := parseTopes(args); err == nil {
			t.Errorf("%v se admitió", args)
		}
	}
}
