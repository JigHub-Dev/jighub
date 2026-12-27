package fuentes

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Lo enlazado desde otro proyecto de la organización se tapa según quién es allí quien lee, no en el proyecto preguntado.
func TestLoEnlazadoDeOtroProyectoSeTapaSegunElSuyo(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	asked, other := project("uno"), project("otro")
	tapado.Registrar(claves.Marcar)
	secret := "ghp_" + "k9Qm2Vx7Tp4Rw8Zs1Nf6Bd3Hj5Lc0Ga2Ye7U"
	for _, sql := range []string{
		`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 3, 'clave ` + secret + `', 'user', 'ana')`,
		`INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			VALUES ($1, 'issue', '3', 'description', 'user', 'ana', 'con ` + secret + `')`,
	} {
		if _, err := pool.Exec(ctx, sql, other.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conv_links (project_id, subject_kind, subject_key, rel, target_project_id, target_kind, target_key, created_by)
		VALUES ($1, 'issue', '3', 'relates', $2, 'land', '1', 'ana')`, other.ID, asked.ID); err != nil {
		t.Fatal(err)
	}

	s := &Service{Q: q, DB: pool}
	c := Consulta{Project: asked, Org: "equipo", Slug: "uno", Viewer: authz.Anonymous(), Objetivo: Objetivo{Path: "a.go"}}
	found := []Fuente{{Clase: Cambio, Ref: "@1"}}
	for _, caso := range []struct {
		name     string
		outsider uuid.UUID // dónde no es miembro
		hidden   bool
	}{{"miembro solo del preguntado", other.ID, true}, {"miembro de los dos", uuid.Nil, false}} {
		reader := tapado.ConFuera(ctx, func(_ context.Context, id uuid.UUID) bool { return id == caso.outsider })
		got, err := s.conversations().Buscar(reader, c, found)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %+v %v", caso.name, got, err)
		}
		if leaked := strings.Contains(got[0].Titulo+got[0].Texto, secret); leaked == caso.hidden {
			t.Errorf("%s: %q %q", caso.name, got[0].Titulo, got[0].Texto)
		}
	}
}
