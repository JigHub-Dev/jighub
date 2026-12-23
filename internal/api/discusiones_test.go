package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Votos a favor de una discusión por la API: solo personas, idempotentes, con la puerta de moderación al poner y sin avisar a nadie.
func TestAPIVotosDeDiscusion(t *testing.T) {
	f := setup(t)
	svc := f.withCommunity()
	ctx := context.Background()
	d, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.ana, Category: "general", Title: "¿Soportar Windows?", IsMaintainer: true})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/discussions/1/vote"
	if d.Number != 1 {
		t.Fatalf("la primera discusión es la 1: %d", d.Number)
	}
	voter := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	readOnly := f.token(t, f.beto, f.beto, authz.ProjectRead)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	notices := func() int {
		var n int
		if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM events) + (SELECT count(*) FROM notifications WHERE kind <> 'retirada')` /* ocultar, más abajo, sí avisa al autor */).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	events := notices()

	// Sin token, 401; con un token de solo lectura, 403; un agente, 403 aunque pueda comentar.
	if code, obj, _ := f.send("POST", base, "", ""); code != 401 {
		t.Fatalf("sin token: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, readOnly, ""); code != 403 {
		t.Fatalf("sin project.comment no se vota: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, agent, ""); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("un agente no vota: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base, agent, ""); code != 403 {
		t.Fatalf("un agente tampoco quita votos: %d %v", code, obj)
	}

	// Votar es idempotente: repetir no suma y `changed` lo dice.
	code, obj, _ := f.send("POST", base, voter, "")
	if code != 200 || obj["voted"] != true || obj["changed"] != true || obj["votes"] != float64(1) || obj["number"] != float64(1) {
		t.Fatalf("votar: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base, voter, ""); code != 200 || obj["changed"] != false || obj["votes"] != float64(1) {
		t.Fatalf("votar otra vez no suma: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base, maint, ""); code != 200 || obj["votes"] != float64(2) {
		t.Fatalf("cada persona suma uno: %d %v", code, obj)
	}
	// Quitar el propio voto; quitar uno que no hay no falla.
	if code, obj, _ = f.send("DELETE", base, voter, ""); code != 200 || obj["voted"] != false || obj["changed"] != true || obj["votes"] != float64(1) {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", base, voter, ""); code != 200 || obj["changed"] != false || obj["votes"] != float64(1) {
		t.Fatalf("quitar sin voto: %d %v", code, obj)
	}
	// La web lo ve igual: es el mismo voto.
	votes, err := svc.VotesOf(ctx, d, &f.ana.ID)
	if err != nil || votes.Counts[d.ID] != 1 || !votes.Mine[d.ID] {
		t.Fatalf("los votos de la API son los de la web: %+v %v", votes, err)
	}

	// Discusión que no existe, número que no es número, proyecto que no se lee.
	for _, path := range []string{"/api/v1/projects/acme/abierto/discussions/99/vote", "/api/v1/projects/acme/abierto/discussions/x/vote", "/api/v1/projects/acme/cerrado/discussions/1/vote"} {
		if code, obj, _ := f.send("POST", path, voter, ""); code != 404 {
			t.Errorf("%s: %d %v", path, code, obj)
		}
	}

	// Bloqueada: no admite votos nuevos, pero se puede quitar el propio.
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET locked = true WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", base, voter, ""); code != 403 || errCode(obj) != "locked" {
		t.Fatalf("discusión bloqueada: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base, maint, ""); code != 200 || obj["voted"] != false {
		t.Fatalf("quitar el propio en una bloqueada: %d %v", code, obj)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET locked = false WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}

	// Oculta: 404 para quien no modera; quien mantiene el proyecto sí la ve.
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = true WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("POST", base, voter, ""); code != 404 {
		t.Fatalf("una discusión oculta no existe para quien no modera: %d", code)
	}
	if code, _, _ := f.send("POST", base, maint, ""); code != 200 {
		t.Fatalf("quien modera la ve: %d", code)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = false WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}

	// Un bloqueo del proyecto frena votar (la misma puerta que comentar) pero no quitar el voto.
	if err := f.q.BlockProjectUser(ctx, store.BlockProjectUserParams{ProjectID: f.pub.ID, UserID: f.beto.ID, Reason: "spam", CreatedBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", base, voter, ""); code != 403 || errCode(obj) != "blocked_in_project" {
		t.Fatalf("bloqueado en el proyecto: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", base, voter, ""); code != 200 {
		t.Fatalf("quitar un voto no pasa por el bloqueo: %d", code)
	}

	// Sin discusiones activadas, 404.
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET discussions_on = false WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("POST", base, maint, ""); code != 404 {
		t.Fatalf("con las discusiones apagadas no hay a qué votar: %d", code)
	}

	// Votar no avisa a nadie: ni un evento nuevo ni una notificación.
	if n := notices(); n != events {
		t.Errorf("votar no registra eventos: antes %d, ahora %d", events, n)
	}
}
