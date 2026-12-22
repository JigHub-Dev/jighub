package jigd_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// TestRealPorRedContenidoGrande entra por red, contra un jigd real y firmando una persona, lo que no cabe en una petición: un archivo
// de 5 MiB leído del disco (tres partes de `blob_put`) y un solo cambio de 1200 archivos que juntos pasan de 3 MiB.
func TestRealPorRedContenidoGrande(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	jd.Import("grande", map[string]string{"a.txt": "a\n"})
	c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert,
		Auth: scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }}})
	if err != nil {
		t.Fatal(err)
	}
	limits, err := c.LandLimits(ctx)
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == jigd.CodeOutdated || err == nil && !limits.Blobs {
		t.Skip("este jigd todavía no recibe contenido grande (blob_put)")
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: ana.Handle})

	big := strings.Repeat("0123456789abcdef", 5<<16) // 5 MiB
	spooled, err := jigd.Spool(t.TempDir(), strings.NewReader(big), int64(len(big)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Land(ctx, jigd.LandInput{Project: "grande", Base: 1, Motive: "un archivo grande", Task: "prueba",
		Files: []jigd.LandFile{{Path: "grande.txt", Source: spooled}}})
	if err != nil || !got.Landed || got.Tx != 2 {
		t.Fatalf("archivo grande: %+v %v", got, err)
	}
	if b, _, err := c.ReadFile(ctx, "grande", 2, "grande.txt", int64(len(big))); err != nil || string(b) != big {
		t.Fatalf("lo subido no es lo enviado: %d bytes, %v", len(b), err)
	}

	files := make([]jigd.LandFile, 1200)
	for i := range files {
		files[i] = jigd.LandFile{Path: fmt.Sprintf("muchos/%04d.txt", i), Content: []byte(fmt.Sprintf("%04d ", i) + strings.Repeat("x", 4<<10))}
	}
	got, err = c.Land(ctx, jigd.LandInput{Project: "grande", Base: 2, Motive: "muchos archivos", Task: "prueba", Files: files})
	if err != nil || !got.Landed || got.Tx != 3 {
		t.Fatalf("muchos archivos: %+v %v", got, err)
	}
	// El primero viajó dentro de la petición y el último por `blob_put`.
	for _, f := range []jigd.LandFile{files[0], files[len(files)-1]} {
		if b, _, err := c.ReadFile(ctx, "grande", 3, f.Path, 0); err != nil || string(b) != string(f.Content) {
			t.Fatalf("%s: %d bytes, %v", f.Path, len(b), err)
		}
	}
}
