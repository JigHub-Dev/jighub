package cuentas

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClasificarInactivas(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	hace := func(d int) time.Time { return now.Add(-time.Duration(d) * 24 * time.Hour) }
	at := func(d int) *time.Time { v := hace(d); return &v }
	sola := uuid.New()
	out := Clasificar([]Persona{
		{ID: uuid.New(), Usuario: "admin", Administra: true, Alta: hace(400)},
		{ID: sola, Usuario: "duena", Alta: hace(400)},
		{ID: uuid.New(), Usuario: "quieta", Alta: hace(400), Actividad: at(100)},
		{ID: uuid.New(), Usuario: "al-dia", Alta: hace(400), Actividad: at(2)},
		{ID: uuid.New(), Usuario: "reactivada", Alta: hace(400), Actividad: at(300), Reactivada: at(1)},
		{ID: uuid.New(), Usuario: "nueva", Alta: hace(3)},
		{ID: uuid.New(), Usuario: "ya", Desactivada: true, Alta: hace(400)},
	}, map[uuid.UUID]bool{sola: true}, now, 90)
	got := map[string]string{}
	for _, x := range out {
		got[x.Usuario] = x.Motivo
	}
	want := map[string]string{"admin": SeQuedaPorAdministrar, "duena": SeQuedaPorUnicaDuena, "quieta": ""}
	if len(got) != len(want) {
		t.Fatalf("inactivas: %v", got)
	}
	for k, v := range want {
		if m, ok := got[k]; !ok || m != v {
			t.Errorf("%s: %q (%v)", k, m, ok)
		}
	}
}
