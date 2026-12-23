package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
)

// jh aviso …: un agente atiende su bandeja entera; sin user.notifications no puede, y el de otro dueño no toca la suya.
func TestJhAvisos(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{}) // las rutas de avisos las registra SetTools
	ctx := context.Background()
	aviso := func(user uuid.UUID, kind, title string) string {
		var id int64
		if err := f.pool.QueryRow(ctx, `INSERT INTO notifications (user_id, kind, urgency, subject, title) VALUES ($1, $2, 'resumen', $3, $3) RETURNING id`, user, kind, title).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(id, 10)
	}
	fila := func(id string) (estado string, pospuesto, guardado bool) {
		if err := f.pool.QueryRow(ctx, `SELECT state, snoozed_until IS NOT NULL, saved_at IS NOT NULL FROM notifications WHERE id = $1`, id).Scan(&estado, &pospuesto, &guardado); err != nil {
			t.Fatal(err)
		}
		return
	}
	uno := aviso(f.bot.ID, "mention", "primero")
	dos := aviso(f.bot.ID, "mention", "segundo")
	resumen := aviso(f.bot.ID, "resumen-dia", "resumen del día")
	deAna := aviso(f.ana.ID, "mention", "de ana")

	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.UserRead, authz.UserNotifications))
	bien := func(args ...string) string {
		t.Helper()
		code, out := jh(args...)
		if code != 0 {
			t.Fatalf("%v: %d %s", args, code, out)
		}
		return out
	}

	if out := bien("aviso", "posponer", uno, "--hasta", "semana"); !strings.Contains(out, "pospuesto hasta") {
		t.Errorf("posponer: %s", out)
	}
	if _, pospuesto, _ := fila(uno); !pospuesto {
		t.Fatal("no quedó pospuesto")
	}
	if out := bien("avisos", "--pospuestos"); !strings.Contains(out, "primero") || !strings.Contains(out, "pospuesto hasta") {
		t.Errorf("avisos --pospuestos: %s", out)
	}
	if code, out := jh("aviso", "posponer", uno, "--hasta", "ayer"); code == 0 {
		t.Errorf("una hora que no vale: %s", out)
	}
	bien("aviso", "despertar", uno)
	if _, pospuesto, _ := fila(uno); pospuesto {
		t.Fatal("no despertó")
	}
	bien("aviso", "hecho", uno)
	bien("aviso", "no-leido", uno)
	if estado, _, _ := fila(uno); estado != "nueva" {
		t.Fatalf("no leído: %s", estado)
	}
	bien("aviso", "guardar", dos)
	if _, _, guardado := fila(dos); !guardado {
		t.Fatal("no se guardó")
	}
	if out := bien("aviso", "todo-hecho"); !strings.Contains(out, "marcados como hechos: 1.") {
		t.Errorf("todo-hecho: %s", out)
	}
	for id, want := range map[string]string{uno: "hecha", dos: "nueva", resumen: "nueva", deAna: "nueva"} {
		if estado, _, _ := fila(id); estado != want {
			t.Errorf("aviso %s: %s, se esperaba %s", id, estado, want)
		}
	}
	bien("aviso", "soltar", dos)
	if _, _, guardado := fila(dos); guardado {
		t.Fatal("no se soltó")
	}

	// Sin user.notifications, nada: ni sobre lo suyo.
	sin := jhDe(t, base, f.token(t, f.bot, f.ana, authz.UserRead))
	for _, args := range [][]string{{"aviso", "posponer", dos, "--hasta", "1h"}, {"aviso", "guardar", dos}, {"aviso", "todo-hecho"}} {
		if code, out := sin(args...); code != 4 {
			t.Errorf("sin permiso %v: %d %s", args, code, out)
		}
	}
	// El agente de otro dueño no ve ni toca estos avisos.
	bot, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno := jhDe(t, base, f.token(t, bot, f.beto, authz.UserRead, authz.UserNotifications))
	for _, args := range [][]string{{"aviso", "no-leido", uno}, {"aviso", "guardar", dos}, {"aviso", "posponer", dos, "--hasta", "1h"}, {"aviso", "despertar", deAna}} {
		if code, out := ajeno(args...); code != 5 {
			t.Errorf("de otro dueño %v: %d %s", args, code, out)
		}
	}
	if code, out := ajeno("aviso", "todo-hecho"); code != 0 || !strings.Contains(out, "marcados como hechos: 0.") {
		t.Errorf("todo-hecho de otro: %d %s", code, out)
	}
	if estado, pospuesto, guardado := fila(dos); estado != "nueva" || pospuesto || guardado {
		t.Errorf("lo ajeno cambió: %s %v %v", estado, pospuesto, guardado)
	}
}
