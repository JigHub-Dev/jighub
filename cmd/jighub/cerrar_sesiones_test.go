package main

import "testing"

func TestLeerCerrarSesiones(t *testing.T) {
	for _, c := range []struct {
		args          []string
		handle        string
		todas, tokens bool
		falla         bool
	}{
		{args: []string{"@Ana"}, handle: "ana"},
		{args: []string{"ana", "--con-tokens"}, handle: "ana", tokens: true},
		{args: []string{"--todas"}, todas: true},
		{args: []string{"--con-tokens", "--todas"}, todas: true, tokens: true},
		{args: nil, falla: true},
		{args: []string{"--con-tokens"}, falla: true},
		{args: []string{"ana", "--todas"}, falla: true},
		{args: []string{"ana", "beto"}, falla: true},
		{args: []string{"--todo"}, falla: true},
	} {
		handle, todas, tokens, err := leerCerrarSesiones(c.args)
		if (err != nil) != c.falla || handle != c.handle || todas != c.todas || tokens != c.tokens {
			t.Errorf("%q: %q %v %v %v", c.args, handle, todas, tokens, err)
		}
	}
}
