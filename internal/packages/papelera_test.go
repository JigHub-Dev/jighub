package packages_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/packages"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Publicar por encima del tope no borra nada, publique un agente o una persona: lo que sobra va a la papelera, se baja, se
// restaura y solo una persona lo elimina.
func TestLoQueSobraAlPublicarSeRecupera(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "lib", Name: "Lib", JigdProject: "lib", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	s := packages.New(pool, t.TempDir())
	person := authz.Actor{ID: uuid.New(), Kind: "user", Handle: "ana"}
	bot := authz.Actor{ID: uuid.New(), Kind: "agent", Handle: "robot"}

	publish := func(version string, by authz.Actor) (packages.Package, error) {
		content := "lib " + version
		file, err := s.Stage(ctx, org.ID, strings.NewReader(content), int64(len(content)), 1<<10)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Discard()
		pkg, _, err := s.Publish(ctx, packages.Publication{Project: p, Format: packages.Generic, Name: "lib", Version: version,
			Filename: "lib.txt", By: by.Handle, ByAgent: !by.IsHuman(), File: file})
		return pkg, err
	}
	must := func(version string, by authz.Actor) packages.Package {
		pkg, err := publish(version, by)
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	pkg := must("1.0.0", person)
	if err := s.SetKeep(ctx, p, pkg, 1, person); err != nil {
		t.Fatal(err)
	}
	must("1.1.0", bot)
	must("1.2.0", bot)    // sobra 1.0.0
	must("1.3.0", person) // sobra 1.1.0

	version := func(n string) packages.Version {
		vs, err := s.Versions(ctx, pkg.ID)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := packages.Find(vs, n)
		if !ok {
			t.Fatalf("no está %s", n)
		}
		return v
	}
	entry := func(n string) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM trash_entries WHERE project_id = $1 AND name = $2`, p.ID, "lib@"+n+" (generic)").Scan(&id); err != nil {
			t.Fatalf("%s no está en la papelera: %v", n, err)
		}
		return id
	}
	for _, n := range []string{"1.0.0", "1.1.0"} {
		v := version(n)
		if v.Trashed.IsZero() || !v.Retracted.IsZero() {
			t.Fatalf("%s: en la papelera %v, retirada %v", n, v.Trashed, v.Retracted)
		}
		f, err := s.Open(v)
		if err != nil {
			t.Fatalf("%s ya no se baja: %v", n, err)
		}
		_ = f.Close()
		entry(n)
	}
	// El número sigue gastado.
	var taken *packages.Error
	if _, err := publish("1.0.0", person); !errors.As(err, &taken) || taken.Status != 409 {
		t.Fatalf("publicar otra vez 1.0.0: %v", err)
	}

	if err := s.Purge(ctx, p, entry("1.0.0"), bot); !errors.Is(err, papelera.ErrPeople) {
		t.Fatalf("un agente no elimina para siempre: %v", err)
	}
	if err := s.Restore(ctx, p, entry("1.0.0")); err != nil {
		t.Fatal(err)
	}
	if v := version("1.0.0"); !v.Trashed.IsZero() {
		t.Fatal("1.0.0 sigue en la papelera")
	}
	// Con etiqueta se queda; sin ella volvería a sobrar en la siguiente publicación.
	if err := s.SetTag(ctx, pkg, "estable", "1.0.0", bot); err != nil {
		t.Fatal(err)
	}
	must("1.4.0", bot)
	if v := version("1.0.0"); !v.Trashed.IsZero() || !slices.Contains(v.Tags, "estable") {
		t.Fatalf("1.0.0 etiquetada: %v %v", v.Trashed, v.Tags)
	}
	if err := s.Purge(ctx, p, entry("1.1.0"), person); err != nil {
		t.Fatal(err)
	}
	if v := version("1.1.0"); v.Retracted.IsZero() || v.File != nil {
		t.Fatalf("1.1.0 eliminada: %v %v", v.Retracted, v.File)
	}
}
