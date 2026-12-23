package onboarding_test

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// jigRestaurado es un jig al que un respaldo devolvió proyectos: nombre → identificador.
type jigRestaurado struct {
	onboarding.Jigd
	ids     map[string]string
	deleted []string
}

func (j *jigRestaurado) ProjectIDs(context.Context) ([]string, map[string]string, error) {
	return slices.Collect(maps.Keys(j.ids)), maps.Clone(j.ids), nil
}

func (j *jigRestaurado) ProjectInfo(_ context.Context, name string) (jigd.Info, error) {
	if id, ok := j.ids[name]; ok {
		return jigd.Info{Project: name, ProjectID: id}, nil
	}
	return jigd.Info{}, &jigd.Error{Op: "project_info", Code: "NotFound"}
}

func (j *jigRestaurado) ExpectProject(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}

func (j *jigRestaurado) ProjectDelete(_ context.Context, name, _, _ string) (jigd.Deleted, error) {
	j.deleted = append(j.deleted, name)
	delete(j.ids, name)
	return jigd.Deleted{}, nil
}

// Al confirmar, en jig se borra solo el proyecto de ese identificador: ni otro que hoy tiene el nombre, ni uno que jighub sigue
// teniendo registrado, ni uno del que no se sabe el identificador.
func TestRestauradoEnJig(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	registrado, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "registrado", Name: "registrado", JigdProject: "registrado", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectJigdCreated(ctx, store.SetProjectJigdCreatedParams{ID: registrado.ID, CreatedMs: 1, ProjectID: "id-registrado"}); err != nil {
		t.Fatal(err)
	}
	jig := &jigRestaurado{Jigd: e.svc.JD, ids: map[string]string{"borrado": "id-borrado", "reusado": "id-nuevo", "registrado": "id-registrado"}}
	e.svc.JD = jig
	for id, kept := range map[string]bool{
		"id-borrado":    false,
		"id-viejo":      false, // hoy el nombre es de otro: jig no tiene ya nada con ese identificador
		"id-registrado": true,
		"":              true,
	} {
		got, err := e.svc.DeleteRestoredInJig(context.Background(), purgados.GoneProject{Project: uuid.New(), JigID: id})
		if err != nil || (got != "") != kept {
			t.Errorf("%q: %q %v", id, got, err)
		}
	}
	if !slices.Equal(jig.deleted, []string{"borrado"}) {
		t.Errorf("borrado en jig: %v", jig.deleted)
	}
}
