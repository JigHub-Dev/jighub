package main

import "testing"

func TestLeerCambioDeAlerta(t *testing.T) {
	c, err := leerCambioDeAlerta([]string{"--correo", "no", "--para", "ana, beto", "--silenciar", "0"})
	if err != nil || c.Correo == nil || *c.Correo || c.Webhook != nil || c.Para == nil || len(*c.Para) != 2 || c.Horas == nil || *c.Horas != 0 {
		t.Fatalf("cambio: %+v %v", c, err)
	}
	for _, bad := range [][]string{nil, {"--correo", "quizá"}, {"--otra"}, {"suelto"}} {
		if _, err := leerCambioDeAlerta(bad); err == nil {
			t.Errorf("%v: no falló", bad)
		}
	}
}
