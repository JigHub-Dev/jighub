package web_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Con SyncAll, lo que otra organización ya registró no gana una segunda fila en la principal; y las que se crearon así antes no
// impiden abrirlo en jig, sin que se borren.
func TestSincronizarNoDuplicaLoDeOtraOrganizacion(t *testing.T) {
	accessMu.Lock()
	publicIn = map[string]bool{}
	accessMu.Unlock()
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	main, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "suyo", Name: "suyo", JigdProject: "suyo", Visibility: authz.VisPublic, CreatedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	lastJigd.mu.Lock()
	lastJigd.copies = append(lastJigd.copies, "suyo")
	lastJigd.mu.Unlock()
	rows := func() (n int) {
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM projects WHERE org_id = $1 AND jigd_project = 'suyo'`, main.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	jigPublic := func() bool { accessMu.Lock(); defer accessMu.Unlock(); return publicIn["suyo"] }

	e.srv.Resync(ctx)
	if n := rows(); n != 0 {
		t.Fatalf("se duplicó en la organización principal: %d filas", n)
	}
	// La fila que dejaba la sincronización de antes.
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: main.ID, Slug: "suyo", Name: "suyo", JigdProject: "suyo", Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	e.srv.SyncVisibility(ctx)
	if !jigPublic() {
		t.Fatal("la fila duplicada no puede dejar cerrado en jig lo que su organización publicó")
	}
	if n := rows(); n != 1 {
		t.Fatalf("la duplicada no se borra: %d", n)
	}
}
