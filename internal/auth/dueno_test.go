package auth_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// La organización de la instalación que usan las pruebas de crear-dueno: la de la configuración por defecto.
var ownerOrg = store.UpsertOrgParams{Slug: "equipo", Name: "Equipo", Private: true}

func TestCreateOwnerJoinsTheInstanceOrg(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()

	// La orden puede correr antes del primer arranque: la organización se crea.
	u, err := a.s.CreateOwner(ctx, "ana", "", ownerOrg)
	if err != nil {
		t.Fatal(err)
	}
	org, err := a.q.GetOrgBySlug(ctx, ownerOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if role, err := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err != nil || role != "owner" {
		t.Fatalf("el dueño quedó con %q en la organización: %v", role, err)
	}
}

func TestOwnerCannotTakeTheOrgName(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	if _, err := a.s.CreateOwner(ctx, ownerOrg.Slug, "", ownerOrg); err == nil {
		t.Fatal("el usuario no puede llamarse como la organización de la instalación")
	}
	if open, err := a.s.SetupOpen(ctx); err != nil || !open {
		t.Fatalf("un nombre rechazado no debe cerrar el registro: %v %v", open, err)
	}
}

func TestRepairOwner(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	u, err := a.s.CreateOwner(ctx, "ana", "", ownerOrg)
	if err != nil {
		t.Fatal(err)
	}
	org, err := a.q.GetOrgBySlug(ctx, ownerOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	member := store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}
	// Así quedaban las cuentas creadas por la terminal.
	if _, err := a.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: org.ID, UserID: u.ID}); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := a.s.RepairOwner(ctx, "", "no-existe"); err == nil {
		t.Fatal("con otra organización configurada no se repara")
	}
	if _, err := a.q.GetOrgBySlug(ctx, "no-existe"); err != pgx.ErrNoRows {
		t.Fatalf("la reparación creó una organización: %v", err)
	}
	got, role, added, err := a.s.RepairOwner(ctx, "", ownerOrg.Slug)
	if err != nil || got.ID != u.ID || role != "owner" || !added {
		t.Fatalf("reparación: %+v %q %v %v", got, role, added, err)
	}
	if _, _, added, err := a.s.RepairOwner(ctx, "@Ana", ownerOrg.Slug); err != nil || added {
		t.Fatalf("repetirla no añade nada: %v %v", added, err)
	}

	// A quien ya es miembro con otro rol no se le toca.
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if _, role, added, err := a.s.RepairOwner(ctx, "ana", ownerOrg.Slug); err != nil || role != "reader" || added {
		t.Fatalf("la reparación cambió un rol existente: %q %v %v", role, added, err)
	}
	if got, err := a.q.GetOrgMemberRole(ctx, member); err != nil || got != "reader" {
		t.Fatalf("rol tras reparar: %q %v", got, err)
	}
}

// Con otra dueña en la organización, sin usuario no se añade una segunda; nombrándola, sí.
func TestRepairOwnerDoesNotAddASecondOwnerUnasked(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	u, err := a.s.CreateOwner(ctx, "ana", "", ownerOrg)
	if err != nil {
		t.Fatal(err)
	}
	org, err := a.q.GetOrgBySlug(ctx, ownerOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	other, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: other.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: org.ID, UserID: u.ID}); err != nil {
		t.Fatal(err)
	}
	if _, _, added, err := a.s.RepairOwner(ctx, "", ownerOrg.Slug); err == nil || added {
		t.Fatalf("añadió una segunda dueña sin nombrarla: %v %v", added, err)
	}
	if _, role, added, err := a.s.RepairOwner(ctx, "ana", ownerOrg.Slug); err != nil || role != "owner" || !added {
		t.Fatalf("nombrándola: %q %v %v", role, added, err)
	}
}

func TestRepairOwnerOnlyForInstanceAdmins(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	if _, err := a.s.CreateOwner(ctx, "ana", "", ownerOrg); err != nil {
		t.Fatal(err)
	}
	other, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{other.Handle, "nadie"} {
		if _, _, _, err := a.s.RepairOwner(ctx, h, ownerOrg.Slug); err == nil {
			t.Errorf("@%s no administra la instalación y no debe entrar como owner", h)
		}
	}
	org, err := a.q.GetOrgBySlug(ctx, ownerOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if in, err := a.q.IsOrgMember(ctx, store.IsOrgMemberParams{OrgID: org.ID, UserID: other.ID}); err != nil || in {
		t.Fatalf("beto quedó en la organización: %v %v", in, err)
	}
}
