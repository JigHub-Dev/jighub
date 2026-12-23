package web_test

import (
	"strconv"
	"strings"
	"testing"
)

// Lo que pide algo no queda debajo de lo que solo cuenta, aunque sea más viejo.
func TestLoQuePideAlgoVaDelante(t *testing.T) {
	b := newBandeja(t)
	b.add(t, b.p, "aprobacion", "Aprobación de ayer")
	b.add(t, b.p, "historia", "Subieron historia de git")
	page := b.page(t, "")
	ask, info := strings.Index(page, "Aprobación de ayer"), strings.Index(page, "Subieron historia de git")
	if ask < 0 || info < 0 || ask > info {
		t.Errorf("orden: pide en %d, cuenta en %d", ask, info)
	}
}

// Con muchos agentes los avisos repetidos caben en una fila y la pestaña los tiene todos.
func TestLaBandejaPliegaYLaPestanaLosEnsena(t *testing.T) {
	b := newBandeja(t)
	for i := range 5 {
		b.add(t, b.p, "parado", "robot-"+strconv.Itoa(i)+" parece parado")
	}
	all := b.page(t, "")
	if !strings.Contains(all, "5 agentes parecen parados") || strings.Contains(all, "robot-0 parece parado") {
		t.Errorf("en «Todo» va una fila")
	}
	tab := b.page(t, "?tipo=parado")
	for i := range 5 {
		if !strings.Contains(tab, "robot-"+strconv.Itoa(i)+" parece parado") {
			t.Errorf("en la pestaña falta robot-%d", i)
		}
	}
}
