package subidas

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestTopePorCuentaConMuchasALaVez(t *testing.T) {
	var p Puerta
	var dentro atomic.Int32
	var salidas []func()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if salir, ok := p.Entrar("atacante"); ok {
				dentro.Add(1)
				mu.Lock()
				salidas = append(salidas, salir)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if dentro.Load() != PorCuenta {
		t.Fatalf("entraron %d a la vez; el tope es %d", dentro.Load(), PorCuenta)
	}
	if salir, ok := p.Entrar("otra"); !ok {
		t.Fatal("el tope de una cuenta no frena a otra")
	} else {
		salir()
	}
	salidas[0]()
	salidas[0]() // soltar dos veces no abre un hueco de más
	if _, ok := p.Entrar("atacante"); !ok {
		t.Fatal("al terminar una subida queda un hueco")
	}
	if _, ok := p.Entrar("atacante"); ok {
		t.Fatal("soltar dos veces abrió un hueco de más")
	}
}
