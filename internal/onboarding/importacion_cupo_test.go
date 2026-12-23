package onboarding_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/store"
)

type cuentaImportar struct {
	onboarding.Jigd
	imports int
}

func (c *cuentaImportar) GitImport(ctx context.Context, project, repo, branch string, history bool) (jigd.GitImported, error) {
	c.imports++
	return c.Jigd.GitImport(ctx, project, repo, branch, history)
}

// sinReservaDelClon no aparta nada para bajar el clon: así se llega con el tope real hasta la puerta de jig.
type sinReservaDelClon struct{ *espacio.Service }

func (sinReservaDelClon) Free(context.Context, uuid.UUID) (int64, bool, error) { return 0, false, nil }

// El tope de GB lo pone jighub y se mira antes de pedir la importación: el token de `git_import` lleva `all:admin` y con él jig no
// aplica sus topes por identidad. (El de proyectos se gasta al pedirla: TestImportacionEnCursoOcupaPlaza.)
func TestImportarSinSitioNoLlegaAJig(t *testing.T) {
	e := newEnv(t)
	imp := e.startRepo("grande", true, authz.VisPrivate)
	spy := &cuentaImportar{Jigd: e.jd.client}
	plans := quota.New(e.svc.Pool, true)
	e.svc.JD, e.svc.Space = spy, sinReservaDelClon{espacio.New(e.svc.Pool, e.jd.client, plans)}
	var zero int32
	if err := store.New(e.db).UpsertQuotaOverride(context.Background(), store.UpsertQuotaOverrideParams{OrgID: e.org.ID, Resource: string(quota.StorageMB), LimitValue: &zero, Note: "prueba"}); err != nil {
		t.Fatal(err)
	}
	if err := e.run(imp.ID, true); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StFailed || !strings.Contains(got.Error, "No se importó nada") || !strings.Contains(got.Error, "ocupa al entrar") {
		t.Fatalf("sin sitio: %s %q", got.State, got.Error)
	}
	if spy.imports != 0 || e.enJig(imp.JigdProject) {
		t.Errorf("no debía llegar a jig: %d peticiones", spy.imports)
	}
}
