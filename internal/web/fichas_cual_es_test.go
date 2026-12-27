package web_test

// Saber cuál es cuál: en las listas de tokens y de sesiones se distingue lo caducado y lo ya reemplazado de lo que sirve, sin
// que cambie quién lo ve ni quién lo corta.

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminalid"
)

func TestLoCaducadoYLoReemplazadoSeDistinguenSinAbrirNada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.cookie = e.loginAs(t, "ana") // recién confirmada: rotar lo pide
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-ana", DisplayName: "Bot de Ana", ResponsibleUserID: &ana.ID, CreatedBy: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	token := func(u uuid.UUID, name, age, life string, from *uuid.UUID) uuid.UUID {
		var id uuid.UUID
		if err := e.pl.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, created_at, expires_at, rotated_from)
			VALUES ($1, $2, 'jh_pat_x', $3, '{project.read}', $4, now() - $5::interval, now() + $6::interval, $7) RETURNING id`,
			u, name, []byte(name), ana.ID, age, life, from).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// El caducado es el más nuevo: sin ordenar saldría el primero.
	live := token(ana.ID, "ficha-viva", "3 days", "60 days", nil)
	soon := token(ana.ID, "ficha-pronta", "2 days", "2 days", nil)
	dead := token(ana.ID, "ficha-muerta", "1 day", "-1 hour", nil)
	old := token(bot.ID, "del-bot-vieja", "20 days", "1 day", nil)
	fresh := token(bot.ID, "del-bot-nueva", "1 hour", "30 days", &old)

	term, err := e.q.GetOAuthAppByClientID(ctx, terminalid.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	machine := func(u store.User, name, age string) uuid.UUID {
		g, err := e.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: term.ID, UserID: u.ID, Scopes: []string{"project.read"},
			Jkt: "jkt-" + name, ApprovedBy: &u.ID, Machine: name})
		if err != nil {
			t.Fatal(err)
		}
		e.sql(t, `UPDATE oauth_grants SET created_at = now() - $2::interval WHERE id = $1`, g.ID, age)
		return g.ID
	}
	refresh := func(grant uuid.UUID, life string) {
		e.sql(t, `INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at) VALUES ($1, 'refresh', $2, '{project.read}', now() + $3::interval)`,
			grant, []byte(uuid.NewString()), life)
	}
	stale := machine(ana, "equipo-olvidado", "40 days")
	refresh(stale, "-10 days")
	used := machine(ana, "equipo-en-uso", "40 days")
	refresh(used, "20 days")
	machine(ana, "equipo-recien-aprobado", "1 minute")
	botStale := machine(bot, "equipo-del-bot", "40 days")
	app := func(name, age, life string) uuid.UUID {
		var id uuid.UUID
		if err := e.pl.QueryRow(ctx, `WITH a AS (INSERT INTO oauth_apps (client_id, name, confidential, redirect_uris, scopes, owner_user_id)
				VALUES ($1, $1, false, '{http://localhost/x}', '{project.read}', $2) RETURNING id)
			INSERT INTO oauth_grants (app_id, user_id, scopes, created_at) SELECT id, $2, '{project.read}', now() - $3::interval FROM a RETURNING id`,
			name, ana.ID, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		refresh(id, life)
		return id
	}
	liveApp := app("app-en-uso", "50 days", "20 days")
	staleApp := app("app-olvidada", "40 days", "-10 days") // la más nueva de las dos: sin ordenar saldría primero

	// Lista de tokens: lo caducado se marca, va al final y no ofrece rotarse.
	body := expect(t, e.get(t, "/ajustes/tokens"), 200, "ficha-viva", "Vence pronto", "Caducado")
	if strings.Contains(body, "/ajustes/tokens/"+dead.String()+"/rotar") {
		t.Fatal("un token caducado ofrece rotarse")
	}
	for _, id := range []uuid.UUID{live, soon} {
		if !strings.Contains(body, "/ajustes/tokens/"+id.String()+"/rotar") {
			t.Fatalf("un token que vale no ofrece rotarse: %s", id)
		}
	}
	if i := strings.Index(body, "ficha-muerta"); i < strings.Index(body, "ficha-viva") || i < strings.Index(body, "ficha-pronta") {
		t.Fatal("el caducado no va al final")
	}
	count := func() (n int) {
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	e.cpost(t, "/ajustes/tokens/"+dead.String()+"/rotar", url.Values{})
	if count() != before {
		t.Fatal("se rotó un token caducado")
	}
	e.cpost(t, "/ajustes/tokens/"+soon.String()+"/rotar", url.Values{})
	if count() != before+1 {
		t.Fatal("no se pudo rotar uno que vale: la negación de arriba no prueba nada")
	}

	// Sesiones: la que ya no puede actuar se dice, y la reemplazada también.
	page := expect(t, e.get(t, "/ajustes/sesiones"), 200, "equipo-olvidado", "Caducada", "Reemplazado", "/ajustes/agentes/bot-ana#cortar-t")
	row := func(id uuid.UUID) string {
		i := strings.Index(page, `id="aparato-`+id.String()+`"`)
		if i < 0 {
			t.Fatalf("no sale %s", id)
		}
		r, _, _ := strings.Cut(page[i:], "</li>")
		return r
	}
	if !strings.Contains(row(stale), "Caducada") || !strings.Contains(row(botStale), "Caducada") || !strings.Contains(row(old), "Reemplazado") {
		t.Fatal("falta la marca de caducada o de reemplazado")
	}
	if strings.Contains(row(used), "Caducada") || strings.Contains(row(fresh), "Reemplazado") || strings.Contains(row(live), "Caducada") {
		t.Fatal("se marca como inútil algo que sirve")
	}
	if strings.Contains(page, `id="aparato-`+dead.String()) {
		t.Fatal("un token caducado sale entre lo que puede actuar")
	}

	// Máquinas y aplicaciones dicen lo mismo que Sesiones: la caducada, marcada y al final.
	item := func(path, action string) (string, int) {
		body := expect(t, e.get(t, path), 200)
		i := strings.Index(body, action)
		if i < 0 {
			t.Fatalf("%s: no sale %s", path, action)
		}
		start := strings.LastIndex(body[:i], `<li class="fila"`)
		return body[start:i], i
	}
	machineRow := func(id uuid.UUID) (string, int) {
		return item("/ajustes/maquinas", "/sesiones/"+id.String()+"/revocar")
	}
	appRow := func(id uuid.UUID) (string, int) {
		return item("/ajustes/aplicaciones", "/ajustes/aplicaciones/"+id.String()+"/retirar")
	}
	staleRow, staleAt := machineRow(stale)
	usedRow, usedAt := machineRow(used)
	if !strings.Contains(staleRow, "Caducada") || strings.Contains(usedRow, "Caducada") || staleAt < usedAt {
		t.Fatal("máquinas: la caducada no se marca o no va al final, o se marca una que sirve")
	}
	oldApp, oldAt := appRow(staleApp)
	goodApp, goodAt := appRow(liveApp)
	if !strings.Contains(oldApp, "Caducada") || strings.Contains(goodApp, "Caducada") || oldAt < goodAt {
		t.Fatal("aplicaciones: la caducada no se marca o no va al final, o se marca una que sirve")
	}

	// Lista de agentes: el token ya rotado no avisa y la sesión caducada no cuenta.
	svc := aparatos.New(e.pl, authz.New(e.q))
	agents, err := svc.Agents(ctx, aparatos.Viewer{Actor: authz.ActorOf(ana)}, "")
	if err != nil || len(agents) != 1 {
		t.Fatalf("agentes: %d %v", len(agents), err)
	}
	if a := agents[0]; a.Credentials != 2 || a.ExpiresNext.Before(time.Now().Add(20*24*time.Hour)) {
		t.Fatalf("credenciales %d, vence %s", a.Credentials, a.ExpiresNext)
	}

	// Quien no responde de nada de esto no lo ve ni lo corta.
	others, err := svc.Agents(ctx, aparatos.Viewer{Actor: authz.ActorOf(beto)}, "")
	if err != nil || len(others) != 0 {
		t.Fatalf("Beto ve agentes ajenos: %d %v", len(others), err)
	}
	e.cookie = e.loginAs(t, "beto")
	theirs := expect(t, e.get(t, "/ajustes/sesiones"), 200)
	theirs += expect(t, e.get(t, "/ajustes/maquinas"), 200) + expect(t, e.get(t, "/ajustes/aplicaciones"), 200)
	for _, no := range []string{"equipo-olvidado", "equipo-del-bot", "del-bot-vieja", "ficha-viva", "bot-ana", "app-olvidada", "app-en-uso"} {
		if strings.Contains(theirs, no) {
			t.Fatalf("Beto ve %s", no)
		}
	}
	e.cpost(t, "/ajustes/aplicaciones/"+staleApp.String()+"/retirar", url.Values{})
	e.cpost(t, "/ajustes/maquinas/sesiones/"+stale.String()+"/revocar", url.Values{})
	for _, id := range []uuid.UUID{stale, botStale} {
		e.cpost(t, "/ajustes/sesiones/aparatos/jh/"+id.String()+"/cerrar", url.Values{})
	}
	e.cpost(t, "/ajustes/sesiones/aparatos/cerrar-cuenta", url.Values{"cuenta": {"bot-ana"}})
	var open int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL`).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 6 {
		t.Fatalf("Beto cerró algo ajeno: quedan %d", open)
	}
}
