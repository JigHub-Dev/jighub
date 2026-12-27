package issueexport_test

import (
	"context"
	"testing"

	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
)

// sinSitio es un jig en el que el proyecto ocupa más que el tope de su dueño.
type sinSitio struct{}

func (sinSitio) Usage(_ context.Context, project string) (jigd.ProjectUsage, error) {
	return jigd.ProjectUsage{Project: project, Bytes: 5 << 20}, nil
}

func (sinSitio) SetProjectQuota(context.Context, string, int64) error { return nil }

// Con el dueño pasado de su tope los issues se pueden seguir sacando: descargar nunca se frena.
func TestExportarIssuesPasadoDelTope(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	pool := e.svc.Pool
	if _, err := pool.Exec(ctx, "INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, false)", e.proj.OrgID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	qs := quota.New(pool, false)
	qs.StorageBaseMB = 1
	e.svc.Space = espacio.New(pool, sinSitio{}, qs)
	if err := e.svc.Space.CheckRoom(ctx, e.proj.OrgID, 1); err == nil {
		t.Fatal("la prueba necesita al dueño pasado de su tope")
	}
	if row := e.export(t); row.State != "ready" {
		t.Fatalf("la exportación quedó %s: %s", row.State, row.Error)
	}
}
