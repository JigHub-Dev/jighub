package notify_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Cada clase llega hasta su parte del cupo, lo de arriba queda para las siguientes, dos procesos cuentan juntos, un envío fallido
// no gasta y la administración se entera una sola vez.
func TestCupoDeCorreoPorClases(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: users[0].ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	email := "admin@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: users[0].ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	var sent, warnings int
	falla := false
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	nuevo := func() *notify.Mailer { // dos «procesos» sobre la misma base
		return &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "j@ejemplo.test", DailyLimit: 20, Reserve: 6}, Now: func() time.Time { return now },
			Transport: func(to, subject, _, _, _ string) error {
				if falla {
					return errors.New("sin red")
				}
				if strings.Contains(subject, "cupo") {
					if to != email {
						t.Errorf("el aviso va a la administración, no a %s", to)
					}
					warnings++
					return nil
				}
				sent++
				return nil
			}}
	}
	a, b := nuevo(), nuevo()
	cabe := func(c notify.Class) int {
		n := 0
		for i := range 30 {
			m := a
			if i%2 == 1 {
				m = b
			}
			err := m.Deliver(ctx, c, "x@ejemplo.test", "asunto", "cuerpo")
			if errors.Is(err, notify.ErrDailyLimit) {
				return n
			}
			if err != nil {
				t.Fatal(err)
			}
			n++
		}
		return n
	}
	falla = true
	if err := a.Deliver(ctx, notify.ClassCode, "x@ejemplo.test", "asunto", "cuerpo"); err == nil || errors.Is(err, notify.ErrDailyLimit) {
		t.Fatalf("debe devolver el fallo del transporte: %v", err)
	}
	falla = false
	// 20 al día: actividad hasta 14, invitaciones hasta 16, seguridad hasta 17, códigos repetidos hasta 18 y el primero del
	// día de una cuenta, hasta 20.
	if n := cabe(notify.ClassActivity); n != 14 {
		t.Fatalf("actividad: %d", n)
	}
	if warnings != 1 {
		t.Fatalf("al aplazar por primera vez se avisa a la administración: %d", warnings)
	}
	// el aviso gastó uno: quedan 15 contados
	if n := cabe(notify.ClassInvite); n != 1 {
		t.Fatalf("invitaciones: %d", n)
	}
	if n := cabe(notify.ClassSecurity); n != 1 {
		t.Fatalf("seguridad: %d", n)
	}
	if n := cabe(notify.ClassCode); n != 1 {
		t.Fatalf("códigos repetidos: %d", n)
	}
	if n := cabe(notify.ClassCodeFirst); n != 2 {
		t.Fatalf("primeros códigos: %d", n)
	}
	if warnings != 1 || sent != 19 {
		t.Fatalf("avisos %d, enviados %d", warnings, sent)
	}
	now = now.Add(24 * time.Hour)
	if n := cabe(notify.ClassActivity); n != 14 {
		t.Fatalf("al día siguiente vuelve el cupo: %d", n)
	}
}

// La actividad que no cabe queda pendiente y sale cuando vuelve a haber cupo.
func TestLoQueNoCabeSeAplaza(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	for _, u := range users[:2] {
		if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: u.ID, Email: u.Handle + "@ejemplo.test", EmailImmediate: true, Digest: "nunca"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindIncident, Subject: "incidente 1", Title: "Incidente", Key: "incidente:p:1"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sent := 0
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "j@ejemplo.test", DailyLimit: 2, Reserve: 1, UnsubKey: []byte("clave de prueba")}, Now: func() time.Time { return now },
		Transport: func(string, string, string, string, string) error { sent++; return nil }}
	if n, err := m.Flush(ctx); err != nil || n != 1 || sent != 1 { // de 2, uno queda reservado: un correo de avisos al día
		t.Fatalf("hoy sale uno: n=%d sent=%d err=%v", n, sent, err)
	}
	now = now.Add(24 * time.Hour)
	if n, err := m.Flush(ctx); err != nil || n != 1 || sent != 2 {
		t.Fatalf("mañana sale el aplazado: n=%d sent=%d err=%v", n, sent, err)
	}
}
