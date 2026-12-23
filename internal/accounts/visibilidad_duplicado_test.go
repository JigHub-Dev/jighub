package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// duplicado abre «web» en la primera organización y añade en otra la fila que deja la sincronización con jigd: privada, sin
// autor y posterior. Mientras nadie le ponga la visibilidad no manda en jig.
func (e *env) duplicado(t *testing.T) (*gateSink, store.Project) {
	t.Helper()
	ctx := context.Background()
	sink := &gateSink{public: map[string]bool{}}
	e.svc.Sink = sink
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "web", Name: "web", JigdProject: "web", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	if public, err := e.svc.ApplyVisibility(ctx, "", "web"); err != nil || !public || !sink.isPublic("web") {
		t.Fatalf("el duplicado sin tocar no manda: %v %v %v", public, sink.isPublic("web"), err)
	}
	return sink, dup
}

// cerrado comprueba que la fila cuenta: ni jighub quiere el proyecto público ni jig lo queda.
func (e *env) cerrado(t *testing.T, sink *gateSink, what string) {
	t.Helper()
	ctx := context.Background()
	public, err := e.svc.ApplyVisibility(ctx, "", "web")
	if err != nil || public || sink.isPublic("web") {
		t.Fatalf("%s: jig quedó abierto: %v %v %v", what, public, sink.isPublic("web"), err)
	}
	if public, err := e.svc.JigPublic(ctx, "web"); err != nil || public {
		t.Fatalf("%s: jighub lo quiere público: %v %v", what, public, err)
	}
}

// Ponerlo en privado cuenta por el proyecto, no por cómo se llamaba: renombrarlo después no reabre jig.
func TestDuplicadoPuestoPrivadoYRenombradoSigueCerrado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink, dup := e.duplicado(t)

	dup, err := e.svc.SetVisibility(ctx, e.caller(e.admin), dup, authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if sink.isPublic("web") {
		t.Fatal("puesto en privado, jig se cierra sin esperar al mantenimiento")
	}
	if _, err := e.svc.RenameProject(ctx, e.caller(e.admin), dup, "sitio", "web"); err != nil {
		t.Fatal(err)
	}
	e.cerrado(t, sink, "renombrado")
}

// Líneas de auditoría que no casan por identificador y nombre de ahora: en la duda la fila cuenta.
func TestDuplicadoEnLaDudaCuenta(t *testing.T) {
	for name, c := range map[string]struct {
		age    int // días; con más de una hora la base no le pone identificador, como en las filas de antes
		slug   string
		detail func(dup uuid.UUID) string
		rename bool
	}{
		"línea de antes, solo con el nombre de entonces": {age: 2, slug: "web", rename: true},
		"línea con su identificador y otro nombre": {slug: "nunca-fue",
			detail: func(dup uuid.UUID) string { return `{"project_id": "` + dup.String() + `"}` }},
		"nombre que fue de otro proyecto": {slug: "web",
			detail: func(uuid.UUID) string { return `{"project_id": "` + uuid.NewString() + `"}` }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			sink, dup := e.duplicado(t)
			detail := `{}`
			if c.detail != nil {
				detail = c.detail(dup.ID)
			}
			if _, err := e.pool.Exec(ctx, `INSERT INTO audit_events (org_id, at, action, resource_kind, resource_id, detail)
				VALUES ($1, now() - make_interval(days => $2), 'project.visibility', 'project', $3, $4)`, dup.OrgID, c.age, c.slug, detail); err != nil {
				t.Fatal(err)
			}
			if c.rename {
				if _, err := e.svc.RenameProject(ctx, e.caller(e.admin), dup, "sitio", "web"); err != nil {
					t.Fatal(err)
				}
			}
			e.cerrado(t, sink, name)
		})
	}
}
