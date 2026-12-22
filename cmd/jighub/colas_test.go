package main

import (
	"fmt"
	"testing"
)

func TestLeerColas(t *testing.T) {
	for _, c := range []struct {
		args  []string
		sale  string
		falla bool
	}{
		{args: nil, sale: "{false  []}"},
		{args: []string{"--tipo", "correo"}, sale: "{false correo []}"},
		{args: []string{"reintentar", "7", "9"}, sale: "{true  [7 9]}"},
		{args: []string{"reintentar", "--tipo", "correo"}, sale: "{true correo []}"},
		{args: []string{"reintentar"}, falla: true},
		{args: []string{"reintentar", "0"}, falla: true},
		{args: []string{"reintentar", "uno"}, falla: true},
		{args: []string{"--tipo"}, falla: true},
		{args: []string{"--tipo", "a", "b"}, falla: true},
		{args: []string{"borrar"}, falla: true},
	} {
		o, err := leerColas(c.args)
		if (err != nil) != c.falla || (!c.falla && fmt.Sprint(o) != c.sale) {
			t.Errorf("%q: %v %v", c.args, o, err)
		}
	}
}
