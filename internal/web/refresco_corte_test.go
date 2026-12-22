package web_test

// Desactivar una cuenta mientras su máquina o su runner refrescan: los dos toman las mismas filas y en el mismo orden (runner,
// autorización, token), así que ninguno muere por abrazo mortal.

import (
	"context"
	"net/url"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestDesactivarMientrasSeRefrescaUnaMaquina(t *testing.T) {
	for _, client := range []string{"jig", "jig-runner"} {
		for _, first := range []string{"el corte", "el refresco"} {
			t.Run(client+", llega antes "+first, func(t *testing.T) { cortarMientrasRefresca(t, client, first) })
		}
	}
}

func cortarMientrasRefresca(t *testing.T, client, first string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.30")
	device, user := e.begin(t, m, client)
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "mini de pruebas")
	if client == "jig" {
		form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}}
		expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	} else {
		expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"mini"}, "proyecto": {e.jig.ID.String()}}), 200, "Runner registrado")
	}
	got, out := e.poll(t, m, client, device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	token := out["refresh_token"].(string)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE users SET is_instance_admin = true WHERE handle = 'carla'")
	admin := mustUser(t, e.env, "carla")
	exec("UPDATE oauth_grants SET last_used_at = NULL") // que el refresco tenga que escribir en la autorización

	// Una tercera transacción retiene la primera fila que piden los dos, para que lleguen en el orden de la prueba.
	hold, err := e.pl.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }()
	row := "SELECT id FROM oauth_grants FOR NO KEY UPDATE"
	if client == "jig-runner" {
		row = "SELECT id FROM runners FOR NO KEY UPDATE"
	}
	if _, err := hold.Exec(ctx, row); err != nil {
		t.Fatal(err)
	}
	blocked := func(n int) {
		t.Helper()
		for got := 0; got < n; {
			if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0`).Scan(&got); err != nil {
				t.Fatalf("esperando %d bloqueados: %v", n, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	cut := make(chan error, 1)
	refreshed := make(chan int, 1)
	cutting := func() {
		svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
		_, err := svc.AdminSetDisabled(ctx, accounts.Caller{Actor: authz.ActorOf(admin)}, "ana", true)
		cut <- err
	}
	refreshing := func() {
		code, _ := e.refresh(t, m, client, token)
		refreshed <- code
	}
	start := []func(){cutting, refreshing}
	if first == "el refresco" {
		start = []func(){refreshing, cutting}
	}
	for i, f := range start {
		go f()
		blocked(i + 1)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-cut; err != nil {
		t.Errorf("la desactivación: %v", err)
	}
	if code := <-refreshed; code != 200 && code != 400 {
		t.Errorf("el refresco: %d", code)
	}
	var alive int
	if err := e.pl.QueryRow(ctx, "SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL").Scan(&alive); err != nil || alive != 0 {
		t.Errorf("autorizaciones vivas: %d %v", alive, err)
	}
}
