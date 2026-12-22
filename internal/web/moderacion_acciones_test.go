package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Vaciar un perfil y deshacerlo devuelve lo que había; mientras dura no se vuelve a llenar.
func TestVaciarUnPerfilSeDeshace(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una"}, "texto": {"texto"}}), 303)
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET bio = 'presentación' WHERE id = $1`, m.beto.ID); err != nil {
		t.Fatal(err)
	}
	ana, err := m.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	ana.IsInstanceAdmin = true
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	c := accounts.Caller{Actor: authz.ActorOf(ana)}
	acc := accounts.New(m.pl, authz.New(m.q.(*store.Queries)))
	bio := func() string {
		var s string
		if err := m.pool(t).QueryRow(ctx, `SELECT bio FROM users WHERE id = $1`, m.beto.ID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if _, err := acc.BlankProfile(ctx, c, "beto", "suplantación"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET bio = 'otra vez' WHERE id = $1`, m.beto.ID); err != nil {
		t.Fatal(err)
	}
	if bio() != "" {
		t.Errorf("un perfil vaciado no se vuelve a llenar: %q", bio())
	}
	// El editor del diseño no dice que se ve.
	expect(t, m.other.get(t, "/ajustes/perfil/diseno"), 200, "La instalación retiró este diseño por moderación")
	w := m.other.cpost(t, "/ajustes/perfil/diseno", url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {"<p>x</p>"}, "css": {""}})
	if f := flashText(t, w); !strings.Contains(f, "no se ve") || strings.Contains(f, "Publicado") {
		t.Errorf("publicar retirado: %q", f)
	}
	acciones, err := acc.ModerationActions(ctx, c)
	if err != nil || len(acciones) != 1 {
		t.Fatalf("acciones: %v %v", acciones, err)
	}
	if err := acc.UndoModeration(ctx, c, acciones[0].ID); err != nil {
		t.Fatal(err)
	}
	if bio() != "presentación" {
		t.Errorf("no volvió la presentación: %q", bio())
	}
}
