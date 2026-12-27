package proposals_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"jighub/internal/proposals"
)

// Quien sube una versión dice de cuál parte: si ya hay otra, no entra y se le dice cuál es.
func TestVersionSobreUnaViejaNoEntra(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	from := func(rev int, text string) error {
		in := readme(text)
		in.Expect(rev)
		_, err := svc.AddRevision(ctx, p, ana, pr.Number, in)
		return err
	}
	if err := from(1, "dos"); err != nil {
		t.Fatal(err)
	}
	err = from(1, "tres")
	var moved *proposals.ErrVersionChanged
	if !errors.As(err, &moved) || !moved.Upload || moved.Seen != 1 || moved.Current != 2 || !slices.Equal(moved.Paths, []string{"README.md"}) {
		t.Fatalf("sobre una vieja: %#v", err)
	}
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "va por la versión 2") {
		t.Fatalf("no dice cuál es la de ahora: %v", err)
	}
	if now, err := svc.Get(ctx, p, pr.Number); err != nil || now.Rev != 2 {
		t.Fatalf("no debía entrar: %+v %v", now, err)
	}
}

// Desde fuera, unos archivos enteros sin @N no pisan lo que ya está en el tronco; lo nuevo no pisa nada.
func TestArchivosSinBaseNoPisanElTronco(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	in := readme("sin base")
	in.RequireBase = true
	if _, err := svc.Create(ctx, p, ana, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "base_tx") {
		t.Fatalf("cambiar sin base: %v", err)
	}
	drop := proposals.Input{Title: "Borra", RequireBase: true, Files: []proposals.FileInput{{Path: "main.go", Delete: true}}}
	if _, err := svc.Create(ctx, p, ana, drop); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "base_tx") {
		t.Fatalf("borrar sin base: %v", err)
	}
	nuevo := proposals.Input{Title: "Nuevo", RequireBase: true, Files: []proposals.FileInput{{Path: "docs/nuevo.md", Content: []byte("a\n")}}}
	pr, err := svc.Create(ctx, p, ana, nuevo)
	if err != nil {
		t.Fatalf("un archivo nuevo sin base: %v", err)
	}
	in.BaseTx = pr.BaseTx
	if _, err := svc.Create(ctx, p, ana, in); err != nil {
		t.Fatalf("cambiar diciendo la base: %v", err)
	}
}

// Un @N mayor que la punta no abre una propuesta: saldría «chocando» sin que nada hubiera cambiado.
func TestBaseQueNoExisteNoEntra(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	in := readme("de más")
	in.BaseTx = 1 << 30
	if _, err := svc.Create(ctx, p, ana, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "No existe @") {
		t.Fatalf("base más allá de la punta: %v", err)
	}
}
