package onboarding

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// historia crea un repositorio desnudo con n confirmaciones seguidas en main.
func historia(t *testing.T, n int) string {
	t.Helper()
	ctx, dir := context.Background(), t.TempDir()
	if _, err := gitRun(ctx, dir, nil, "", "init", "--bare", "-q"); err != nil {
		t.Fatal(err)
	}
	stream := strings.Repeat("commit refs/heads/main\ncommitter a <a@example.com> 1700000000 +0000\ndata 0\n\n", n)
	if _, err := gitRun(ctx, dir, nil, stream, "fast-import", "--quiet"); err != nil {
		t.Fatal(err)
	}
	return dir
}

// La lista pasa de los 32 MiB que se guardan de una salida de git y aun así se lee entera.
func TestCadenaDeUnaHistoriaMuyLarga(t *testing.T) {
	if testing.Short() {
		t.Skip("crea 420.000 confirmaciones")
	}
	const n = 420_000
	chain, drop, err := firstParentChain(context.Background(), historia(t, n), "refs/heads/main")
	defer drop()
	if err != nil || len(chain) != n {
		t.Fatalf("%d confirmaciones, %v", len(chain), err)
	}
}

// Pasado el tope de la lista el espejo se pausa: no se queda fallando en cada intervalo ni se come la memoria.
func TestCadenaConTope(t *testing.T) {
	dir, before := historia(t, 5), maxChain
	defer func() { maxChain = before }()
	maxChain = 5
	chain, drop, err := firstParentChain(context.Background(), dir, "refs/heads/main")
	drop()
	if err != nil || len(chain) != 5 {
		t.Fatalf("en el tope: %d, %v", len(chain), err)
	}
	maxChain = 4
	var f *Failure
	if _, _, err := firstParentChain(context.Background(), dir, "refs/heads/main"); !errors.As(err, &f) || !f.Permanent || f.Code != PauseTooBig {
		t.Fatalf("pasado el tope: %v", err)
	}
}

// OccupyLongHistory hace que cualquier historia sea muy larga y ocupa el turno de esas, como otra corrida; free lo suelta.
// Cambia cosas de todo el proceso: la prueba que la llame no puede ser paralela (buildEnv, no newEnv).
func OccupyLongHistory(t *testing.T) (free func()) {
	t.Helper()
	// t.Setenv entra en pánico en una prueba paralela: así falla siempre, y no solo cuando otra corrida de espejo coincide.
	t.Setenv("JIGHUB_PRUEBA_HISTORIA_OCUPADA", "1")
	before := bigChain
	bigChain = 0
	longListing <- struct{}{}
	free = sync.OnceFunc(func() { <-longListing })
	t.Cleanup(func() {
		free()
		bigChain = before
	})
	return free
}

// De las historias muy largas hay una a la vez, y su turno dura hasta que se suelta la lista, no hasta que se lee.
func TestUnaSolaHistoriaMuyLargaALaVez(t *testing.T) {
	ctx, larga, corta := context.Background(), historia(t, 5), historia(t, 3)
	beforeBig, beforeMax := bigChain, maxChain
	defer func() { bigChain, maxChain = beforeBig, beforeMax }()
	bigChain = 3
	list := func(dir string) (func(), error) {
		_, drop, err := firstParentChain(ctx, dir, "refs/heads/main")
		return drop, err
	}
	first, err := list(larga)
	if err != nil {
		t.Fatal(err)
	}
	var f *Failure
	if _, err := list(larga); !errors.Is(err, ErrPersonBusy) || errors.As(err, &f) {
		t.Fatalf("con el turno tomado: %v", err)
	}
	small, err := list(corta)
	if err != nil {
		t.Fatalf("una corta no pide turno: %v", err)
	}
	small()
	first()
	maxChain = 4 // falla ya con el turno tomado: tiene que soltarlo
	if _, err := list(larga); !errors.As(err, &f) {
		t.Fatalf("pasado el tope: %v", err)
	}
	maxChain = beforeMax
	again, err := list(larga)
	if err != nil {
		t.Fatalf("suelto el turno: %v", err)
	}
	again()
}
