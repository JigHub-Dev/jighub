package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/claves"
)

// Con más hallazgos de los que se listan, la respuesta lo dice; con los justos, no.
func TestLaListaDeClavesAvisaCuandoRecorta(t *testing.T) {
	f := setup(t)
	f.a.SetSecrets(&claves.Service{Q: f.q})
	const url = "/api/v1/projects/acme/cerrado/secrets?limit=1"
	token := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	add := func(from, to int) {
		t.Helper()
		if _, err := f.pool.Exec(context.Background(), `INSERT INTO leaked_secrets (project_id, org_id, fingerprint, rule, path, line, tx)
			SELECT $1, $2, int4send(n), 'aws', 'a.env', n, 1 FROM generate_series($3::int, $4::int) AS n`, f.priv.ID, f.priv.OrgID, from, to); err != nil {
			t.Fatal(err)
		}
	}
	add(1, claves.MaxList)
	if code, obj, arr, _ := f.get(url, token); code != 200 || len(arr) != 1 || obj["truncated"] != nil {
		t.Fatalf("con las justas: %d %v", code, obj)
	}
	add(claves.MaxList+1, claves.MaxList+1)
	if code, obj, arr, _ := f.get(url, token); code != 200 || len(arr) != 1 || obj["truncated"] != true {
		t.Fatalf("una de más: %d %v", code, obj)
	}
}
