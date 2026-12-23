package informeuso

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/cuentas"
)

func TestResumirPersonas(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	hace := func(d int) time.Time { return now.Add(-time.Duration(d) * 24 * time.Hour) }
	at := func(d int) *time.Time { v := hace(d); return &v }
	sum, list := Resumir([]cuentas.Persona{
		{Usuario: "ana", Administra: true, Alta: hace(400), Actividad: at(1)},
		{Usuario: "beto", Alta: hace(400), Actividad: at(200)},
		{Usuario: "carla", Alta: hace(5)},                                      // recién llegada: aún no es inactiva
		{Usuario: "dani", Alta: hace(400)},                                     // nunca entró
		{Usuario: "eva", Desactivada: true, Alta: hace(400), Actividad: at(1)}, // desactivada, no cuenta como activa
	}, now, 90)
	if sum != (Personas{Total: 5, Active: 2, Inactive: 2, Disabled: 1, NeverSeen: 2}) {
		t.Fatalf("resumen: %+v", sum)
	}
	want := []string{Activa, Inactiva, Activa, Inactiva, Desactivada}
	for i, c := range list {
		if c.State != want[i] {
			t.Errorf("%s: %s", c.Handle, c.State)
		}
	}
}

func TestInformeEnCSV(t *testing.T) {
	inf := Informe{Organizations: []Organizacion{{Slug: "acme", Name: "=1+1\nx", Members: 2, Projects: 1, Code: 10, Total: 10}},
		Accounts: []Cuenta{{Handle: "ana", State: Activa, CreatedAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}}}
	var orgs, accounts strings.Builder
	if err := inf.WriteCSV(&orgs, SeccionOrgs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(orgs.String(), "acme,'=1+1 x,2,1,0,10,0,0,0,10\n") {
		t.Errorf("organizaciones: %q", orgs.String())
	}
	if err := inf.WriteCSV(&accounts, SeccionCuentas); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(accounts.String(), "ana,active,false,2027-01-01T00:00:00Z,\n") {
		t.Errorf("cuentas: %q", accounts.String())
	}
	if inf.WriteCSV(&orgs, "otra") == nil {
		t.Error("una parte que no existe no se escribe")
	}
}
