package web

import (
	"testing"
	"time"
)

func TestCacheDropForgetsOnlyThePrefixes(t *testing.T) {
	c := newCache(100)
	n := 0
	load := func() (int, error) { n++; return n, nil }
	for _, k := range []string{"status:jig", "swarm:jig", "status:otro", "show:jig:3"} {
		if _, err := memo(c, k, time.Minute, load); err != nil {
			t.Fatal(err)
		}
	}
	c.drop("status:jig", "swarm:jig")
	before := n
	for _, k := range []string{"status:jig", "swarm:jig"} {
		memo(c, k, time.Minute, load)
	}
	if n != before+2 {
		t.Errorf("lo olvidado se vuelve a cargar: %d cargas nuevas, quería 2", n-before)
	}
	for _, k := range []string{"status:otro", "show:jig:3"} {
		memo(c, k, time.Minute, load)
	}
	if n != before+2 {
		t.Error("lo de otro proyecto y lo inmutable no se toca")
	}
}

func TestCacheDropDiscardsALoadThatStartedBefore(t *testing.T) {
	c := newCache(100)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan int)
	go func() {
		v, _ := memo(c, "status:jig", time.Minute, func() (int, error) {
			close(started)
			<-release
			return 1, nil // lo que jigd dijo antes del cambio
		})
		done <- v
	}()
	<-started
	c.drop("status:jig")
	// Una petición posterior al cambio no se une a la carga vieja: lee lo nuevo.
	v, _ := memo(c, "status:jig", time.Minute, func() (int, error) { return 2, nil })
	if v != 2 {
		t.Errorf("tras el drop se vuelve a cargar: %d", v)
	}
	close(release)
	<-done
	// Y lo viejo, al terminar, no pisa lo nuevo.
	if v, _ := memo(c, "status:jig", time.Minute, func() (int, error) { return 3, nil }); v != 2 {
		t.Errorf("la carga anterior al drop no se guarda: %d", v)
	}
}

// Lo que no cambia nunca se guarda aunque mientras se calculaba se olvidara otra cosa, y quien llega entre tanto no lo calcula.
func TestMemoFixedSobreviveAUnDrop(t *testing.T) {
	c := newCache(100)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan int)
	go func() {
		v, _ := memoFixed(c, "cmpstat:jig:1:2:", func() (int, error) {
			close(started)
			<-release
			return 1, nil
		})
		done <- v
	}()
	<-started
	c.drop("status:otro")
	close(release)
	<-done
	v, _ := memoFixed(c, "cmpstat:jig:1:2:", func() (int, error) { t.Error("se volvió a calcular"); return 2, nil })
	if v != 1 {
		t.Errorf("guardado: %d", v)
	}
}
