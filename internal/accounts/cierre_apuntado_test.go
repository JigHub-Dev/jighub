package accounts_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La base apunta el cierre en la misma transacción, venga de donde venga el cambio.
func TestLaBaseApuntaTodoCierre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mk := func(name, vis string) store.Project {
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: name, Name: name, JigdProject: name, Visibility: vis})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	cierres := func() []string {
		names, err := e.q.ListCutoffCloses(ctx)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(names)
		return names
	}
	apuntado := func(name string) bool {
		ok, err := e.q.IsClosePending(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	mk("nace-privado", authz.VisPrivate)
	mk("nace-interno", authz.VisInternal)
	pub := mk("nace-publico", authz.VisPublic)
	if !apuntado("nace-privado") || !apuntado("nace-interno") || apuntado("nace-publico") {
		t.Fatal("se apunta lo que nace sin ser público")
	}
	if got := cierres(); len(got) != 0 {
		t.Fatalf("un alta no saca nada de los tokens: %v", got)
	}

	// Una copia baja con su original sin que nadie la nombre.
	child := mk("copia", authz.VisPublic)
	if err := e.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: child.ID, OriginProjectID: &pub.ID}); err != nil {
		t.Fatal(err)
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.WithTx(tx).SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: pub.ID, Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if apuntado("nace-publico") || apuntado("copia") {
		t.Fatal("lo revertido no queda apuntado")
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: pub.ID, Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	if got := cierres(); !slices.Equal(got, []string{"copia", "nace-publico"}) {
		t.Fatalf("original y copia: %v", got)
	}

	// El origen se adopta sin nombrar la visibilidad: la baja un disparador anterior.
	late := mk("copia-tardia", authz.VisPublic)
	if err := e.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: late.ID, OriginProjectID: &pub.ID}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cierres(), "copia-tardia") {
		t.Fatalf("la bajó el disparador de copias: %v", cierres())
	}

	borrado := mk("borrado", authz.VisPublic)
	if _, err := e.pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, borrado.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cierres(), "borrado") {
		t.Fatalf("borrar la fila de un público: %v", cierres())
	}

	// Un cierre que se sabe fallido lo es aunque solo estuviera por comprobar.
	if err := e.q.AddPendingClose(ctx, "nace-privado"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cierres(), "nace-privado") {
		t.Fatalf("sigue en los tokens: %v", cierres())
	}

	// Confirmar borra solo lo que había al leer.
	viejo, err := e.q.PendingCloseVersion(ctx, "nace-interno")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE jigd_project = 'nace-interno'`); err != nil {
		t.Fatal(err)
	}
	if err := e.q.DeletePendingClose(ctx, store.DeletePendingCloseParams{JigdProject: "nace-interno", Version: viejo}); err != nil {
		t.Fatal(err)
	}
	if !apuntado("nace-interno") {
		t.Fatal("un apunte posterior a la lectura se queda")
	}
}
