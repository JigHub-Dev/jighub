package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func init() {
	escrituras["PATCH /api/v1/user/notification-settings"] = struct{ api, web string }{"user.notification_settings", "la propia cuenta, de una persona"}
}

// Cada persona cambia solo lo suyo, sin tocar la dirección; un agente y un token sin el permiso no cambian nada.
func TestAjustesDeAvisosSoloLosPropios(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	const route = "/api/v1/user/notification-settings"
	ana := m.token(t, m.ana, m.ana, authz.UserRead, authz.UserNotifySettings)
	beto := m.token(t, m.beto, m.beto, authz.UserRead, authz.UserNotifySettings)
	plain := m.token(t, m.ana, m.ana, authz.UserRead, authz.UserNotifications)
	bot := m.token(t, m.bot, m.ana, authz.UserRead, authz.UserNotifySettings)
	if _, err := m.pool.Exec(ctx, `INSERT INTO notification_prefs (user_id, email, email_immediate, digest) VALUES ($1, 'ana@example.com', false, 'nunca')`, m.ana.ID); err != nil {
		t.Fatal(err)
	}

	for _, who := range []string{plain, bot} {
		if code, obj, _ := m.send("PATCH", route, who, `{"immediate":true}`); code != http.StatusForbidden {
			t.Fatalf("cambió sin poder: %d %v", code, obj)
		}
	}
	code, obj, _ := m.send("PATCH", route, ana, `{"immediate":true,"digest":"dia","emails":{"mencion":false},"mute_agents":["ruidoso"]}`)
	if code != http.StatusOK || obj["immediate"] != true || obj["digest"] != "dia" || obj["emails"].(map[string]any)["mencion"] != false {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	var email string
	if err := m.pool.QueryRow(ctx, `SELECT email FROM notification_prefs WHERE user_id = $1`, m.ana.ID).Scan(&email); err != nil || email != "ana@example.com" {
		t.Fatalf("la dirección cambió: %q %v", email, err)
	}

	// Otra cuenta ve lo suyo, no lo de Ana, y lo que cambia no la toca.
	code, obj, _ = m.send("GET", route, beto, "")
	if code != http.StatusOK || obj["immediate"] != false || obj["digest"] != "nunca" || len(obj["muted_agents"].([]any)) != 0 {
		t.Fatalf("Beto ve lo de Ana: %d %v", code, obj)
	}
	m.send("PATCH", route, beto, `{"unmute_agents":["ruidoso"],"emails":{"mencion":true}}`)
	_, obj, _ = m.send("GET", route, ana, "")
	if len(obj["muted_agents"].([]any)) != 1 || obj["emails"].(map[string]any)["mencion"] != false {
		t.Fatalf("Beto tocó lo de Ana: %v", obj)
	}

	for _, body := range []string{`{"digest":"mensual"}`, `{"emails":{"seguridad":false}}`, `{"email":"otra@example.com"}`} {
		if code, obj, _ := m.send("PATCH", route, ana, body); code != http.StatusUnprocessableEntity && code != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
}
