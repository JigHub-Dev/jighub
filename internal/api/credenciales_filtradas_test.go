package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Sin tener el secreto entero no se toca nada; presentándolo se anula ese y solo ese, y la respuesta no cuenta nada.
func TestAnularUnSecretoPresentandoloNoTocaNadaMas(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	visto := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	hermano := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	propio := m.token(t, m.ana, m.ana, authz.UserRead)
	scim, _, err := m.acc.CreateScimToken(ctx, m.caller(m.olga), m.org, "Okta", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	vivos := func() (n int) {
		if err := m.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL) +
			(SELECT count(*) FROM scim_tokens WHERE revoked_at IS NULL)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	antes := vivos()
	anular := func(secreto string) string {
		code, obj, _ := m.send("POST", "/api/v1/credentials/revoke", "", `{"token":"`+secreto+`"}`)
		if code != http.StatusOK {
			t.Fatalf("anular: %d %v", code, obj)
		}
		return fmt.Sprint(obj)
	}

	// Casi el secreto, o uno inventado: no muere nada y la respuesta es la de siempre.
	casi := visto[:len(visto)-1] + "0"
	if casi == visto {
		casi = visto[:len(visto)-1] + "1"
	}
	inventado := anular("jh_pat_" + strings.Repeat("A", 40))
	if got := anular(casi); got != inventado || vivos() != antes {
		t.Fatalf("un secreto que no es cambió algo o contestó distinto: %s, %d de %d", got, vivos(), antes)
	}

	if got := anular(visto); got != inventado {
		t.Errorf("la respuesta delata que existía: %s != %s", got, inventado)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", visto, ""); code != http.StatusUnauthorized {
		t.Errorf("el presentado sigue valiendo: %d", code)
	}
	for _, otro := range []string{hermano, propio} {
		if code, _, _ := m.send("GET", "/api/v1/user", otro, ""); code != http.StatusOK {
			t.Errorf("cayó un token que nadie presentó: %d", code)
		}
	}
	if vivos() != antes-1 {
		t.Errorf("quedan %d vivos de %d", vivos(), antes)
	}
	if got := anular(visto); got != inventado {
		t.Errorf("uno ya anulado contesta distinto: %s", got)
	}

	// El aviso va a quien responde (la persona del agente), una sola vez y sin el secreto.
	var quien, detalle string
	var lineas int
	if err := m.pool.QueryRow(ctx, `SELECT count(*), coalesce(min(resource_id), ''), coalesce(min(detail::text), '') FROM audit_events
		WHERE action = 'credential.revoked_by_holder'`).Scan(&lineas, &quien, &detalle); err != nil {
		t.Fatal(err)
	}
	if lineas != 1 || quien != "ana" || strings.Contains(detalle, visto) || strings.Contains(detalle, visto[7:]) {
		t.Errorf("auditoría: %d líneas, para %q: %s", lineas, quien, detalle)
	}

	// El de una organización lo responden sus dueñas.
	anular(scim)
	if vivos() != antes-2 {
		t.Errorf("el token SCIM presentado sigue vivo")
	}
	if err := m.pool.QueryRow(ctx, `SELECT resource_id FROM audit_events WHERE action = 'credential.revoked_by_holder' AND detail->>'clase' = 'scim'`).Scan(&quien); err != nil || quien != "olga" {
		t.Errorf("aviso SCIM para %q: %v", quien, err)
	}
}

func TestAnularSecretosTieneTopeYNoRepiteLoRecibido(t *testing.T) {
	m := withAccounts(t)
	code, obj, _ := m.send("POST", "/api/v1/credentials/revoke", "", `{"token":"contraseña-de-otra-cosa"}`)
	if code != http.StatusBadRequest || strings.Contains(fmt.Sprint(obj), "contraseña-de-otra-cosa") {
		t.Fatalf("formato: %d %v", code, obj)
	}
	body := `{"token":"jh_pat_` + strings.Repeat("B", 40) + `"}`
	for i := 2; i <= 10; i++ {
		if code, obj, _ := m.send("POST", "/api/v1/credentials/revoke", "", body); code != http.StatusOK {
			t.Fatalf("intento %d: %d %v", i, code, obj)
		}
	}
	if code, _, _ := m.send("POST", "/api/v1/credentials/revoke", "", body); code != http.StatusTooManyRequests {
		t.Errorf("sin tope de intentos: %d", code)
	}
}
