package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// jh tableros: el agente de quien mantiene los lleva; el de otro dueño que no puede, recibe un no; lo que se pierde para
// siempre no lo borra ninguno.
func TestJhTableros(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	ajeno, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct {
		u    store.User
		role string
	}{{f.ana, "maintainer"}, {f.bot, "maintainer"}, {f.beto, "contributor"}, {ajeno, "maintainer"}} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: m.u.ID, Role: m.role}); err != nil {
			t.Fatal(err)
		}
	}
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.UserRead}
	base := f.servidor(t)
	bot, otro := jhDe(t, base, f.token(t, f.bot, f.ana, all...)), jhDe(t, base, f.token(t, ajeno, f.beto, all...))

	pide := func(jh func(...string) (int, string), want int, args ...string) string {
		t.Helper()
		code, out := jh(args...)
		if code != want {
			t.Fatalf("jh %s: %d %s, esperaba %d", strings.Join(args, " "), code, out, want)
		}
		return out
	}
	pide(bot, 0, "tablero", "crear", "acme", "--titulo", "Camino")
	pide(bot, 0, "tablero", "item", "nuevo", "acme", "1", "--titulo", "Idea")
	if out := pide(bot, 0, "tableros", "acme"); !strings.Contains(out, "Camino") {
		t.Fatalf("lista: %s", out)
	}
	if out := pide(bot, 0, "tablero", "items", "acme", "1"); !strings.Contains(out, "Idea") {
		t.Fatalf("ítems: %s", out)
	}
	pide(bot, 0, "tablero", "opcion", "crear", "acme", "1", "Estado", "En revisión")
	pide(bot, 7, "tablero", "campo", "borrar", "acme", "1", "Estado") // con valores puestos pide confirmar cuántos (--valores)
	// Añadir con la columna puesta; un valor que no vale no deja nada añadido.
	pide(bot, 0, "tablero", "item", "nuevo", "acme", "1", "--titulo", "Con columna", "Estado=En revisión")
	if out := pide(bot, 0, "tablero", "items", "acme", "1", "--filtro", `Estado:"En revisión"`); !strings.Contains(out, "Con columna") {
		t.Fatalf("el ítem no quedó en la columna: %s", out)
	}
	if code, out := bot("tablero", "item", "nuevo", "acme", "1", "--titulo", "A medias", "Estado=No existe"); code == 0 || !strings.Contains(out, "En revisión") {
		t.Fatalf("opción que no está: %d %s", code, out)
	}
	if out := pide(bot, 0, "tablero", "items", "acme", "1"); strings.Contains(out, "A medias") {
		t.Fatalf("quedó a medias: %s", out)
	}
	pide(otro, 0, "tablero", "ver", "acme", "1") // lo lee por ser de la organización
	pide(otro, 4, "tablero", "item", "nuevo", "acme", "1", "--titulo", "No")
	pide(otro, 4, "tablero", "cerrar", "acme", "1")
}
