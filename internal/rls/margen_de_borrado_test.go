package rls_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

// El margen de borrado de una organización (org_deletion_grace) es lo que le da siete días para arrepentirse: otra
// organización no puede leerlo, quitarlo, ponérselo ni pasárselo a sí misma.
func TestOtraOrganizacionNoTocaElMargenDeBorrado(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	ctx := context.Background()
	all := rls.Maintenance(ctx, "prueba")
	org := func(slug string) (id uuid.UUID) {
		if err := admin.QueryRow(all, "INSERT INTO organizations (slug, name) VALUES ($1, $1) RETURNING id", slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, other := org("margen-propia"), org("margen-ajena")
	asMine, asOther := rls.WithOrg(ctx, mine), rls.WithOrg(ctx, other)
	denied := func(what string, err error) {
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Errorf("%s: se esperaba el rechazo de la política (42501), no %v", what, err)
		}
	}

	_, err := app.Exec(asOther, "INSERT INTO org_deletion_grace (org_id) VALUES ($1)", mine)
	denied("poner el margen a otra", err)
	if _, err := app.Exec(asMine, "INSERT INTO org_deletion_grace (org_id) VALUES ($1)", mine); err != nil {
		t.Fatal(err)
	}
	var seen int
	if err := app.QueryRow(asOther, "SELECT count(*) FROM org_deletion_grace").Scan(&seen); err != nil || seen != 0 {
		t.Errorf("otra organización ve %d filas: %v", seen, err)
	}
	for what, sql := range map[string]string{
		"cambiarlo": "UPDATE org_deletion_grace SET since = now() - interval '30 days' WHERE org_id = $1",
		"quitarlo":  "DELETE FROM org_deletion_grace WHERE org_id = $1",
	} {
		if res, err := app.Exec(asOther, sql, mine); err != nil || res.RowsAffected() != 0 {
			t.Errorf("%s desde otra organización: %d filas, %v", what, res.RowsAffected(), err)
		}
	}
	_, err = app.Exec(asMine, "UPDATE org_deletion_grace SET org_id = $1 WHERE org_id = $2", other, mine)
	denied("pasarlo a otra", err)
	if err := app.QueryRow(asMine, "SELECT count(*) FROM org_deletion_grace WHERE since > now() - interval '1 day'").Scan(&seen); err != nil || seen != 1 {
		t.Errorf("la propia debe seguir con su fila intacta: %d, %v", seen, err)
	}
}
