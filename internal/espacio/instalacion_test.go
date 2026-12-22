package espacio_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/espacio"
	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Cada dueño cabe en su tope y la suma no cabe en el disco: lo que los proyectos de todos pueden llegar a ocupar, más los
// adjuntos, no pasa del tope de la instalación, y ninguno se queda sin poder guardar.
func TestElTopeDeLaInstalacion(t *testing.T) {
	const total = 20 * mb
	e := newEnv(t, 100)
	e.svc.Total = total
	var owners []espacio.Owner
	var orgs []store.Organization
	var projects []store.Project
	var names []string
	for _, h := range []string{"ana", "bea", "carla"} {
		u := e.person(h)
		o := e.org(h, "gratis", u)
		owners, orgs = append(owners, espacio.Person(u.ID)), append(orgs, o)
		projects, names = append(projects, e.project(o, "app")), append(names, h+"-app")
	}
	bounded := func(attachments int64) {
		t.Helper()
		_, possible := e.jig.total(names...)
		// Un tope de 1 byte es «nada más», lo menos que admite jig (0 lo quitaría): en un proyecto vacío no cuenta como hueco.
		for _, n := range names {
			if e.jig.quota[n] == 1 && e.jig.bytes[n] == 0 {
				possible--
			}
		}
		if possible+attachments > total {
			t.Fatalf("la suma de topes (%d) y adjuntos (%d) pasa de la instalación (%d)", possible, attachments, total)
		}
	}
	for range 2 {
		for _, o := range owners {
			e.balance(o)
			bounded(0)
		}
	}
	for _, n := range names {
		if e.jig.land(n, total) {
			t.Fatalf("%s pudo llenar la instalación él solo", n)
		}
		if !e.jig.land(n, 2*mb) {
			t.Fatalf("%s se quedó sin sitio habiendo de sobra", n)
		}
		bounded(0)
	}
	// A ana le cabe en su tope de 100 MB, pero no en la instalación: el rechazo lo dice y no le culpa.
	rel := e.release(projects[0])
	err := e.attach(orgs[0], rel, 15*mb)
	var full *quota.Exceeded
	if !errors.As(err, &full) || !full.Installation {
		t.Fatalf("quería el rechazo de la instalación, dio %v", err)
	}
	if why := e.svc.Explain(context.Background(), orgs[0].ID, owners[0].ID, 15*mb); !strings.Contains(why, "No es por tu cuenta") {
		t.Fatalf("no es culpa de su cuenta: %q", why)
	}
	if err := e.attach(orgs[0], rel, mb); err != nil {
		t.Fatal(err)
	}
	for _, o := range owners {
		e.balance(o)
		bounded(mb)
	}
}

// Sin tope por dueño (instalación propia) el de la instalación manda igual: los proyectos llevan tope en jig.
func TestElTopeDeLaInstalacionSinTopePorDueno(t *testing.T) {
	e := newEnv(t, 0)
	e.svc.Total = 10 * mb
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "app")
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, possible := e.jig.total("ana-app"); possible == 0 || possible > 10*mb {
		t.Fatalf("el proyecto quedó con tope %d", possible)
	}
}

// La administración se entera antes de llegar: al 70 % y otra vez al 85 %, una sola vez cada escalón.
func TestAvisoAntesDeLlenarLaInstalacion(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 10 * mb
	admin := e.person("raiz")
	e.exec("UPDATE users SET is_instance_admin = true WHERE id = $1", admin.ID)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	sweep := func() {
		t.Helper()
		if err := e.svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if len(e.mail.sent) != 0 {
		t.Fatalf("sin nada guardado no se avisa: %+v", e.mail.sent)
	}
	if err := e.attach(org, rel, 8*mb); err != nil {
		t.Fatal(err)
	}
	sweep()
	sweep()
	if len(e.mail.sent) != 1 || e.mail.sent[0].to != "raiz@example.test" || e.mail.sent[0].class != notify.ClassActivity {
		t.Fatalf("un aviso a la administración: %+v", e.mail.sent)
	}
	if err := e.attach(org, rel, 3*mb/2); err != nil {
		t.Fatal(err)
	}
	sweep()
	sweep()
	if len(e.mail.sent) != 2 || e.mail.sent[1].class != notify.ClassSecurity {
		t.Fatalf("el urgente, una vez: %+v", e.mail.sent)
	}
}

// En el tope de la instalación no entra contenido, pero se lee y se borra (también un `land` que solo quita), y al borrar vuelve
// a caber. El aviso no culpa a la persona.
func TestEnElTopeDeLaInstalacionSeLeeYSeBorra(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 5 * mb
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	e.jig.land("ana-app", mb)
	if err := e.attach(org, rel, 4*mb); err != nil {
		t.Fatalf("cabe justo: %v", err)
	}
	var full *quota.Exceeded
	if err := e.attach(org, rel, 1); !errors.As(err, &full) || !full.Installation {
		t.Fatalf("quería el rechazo de la instalación, dio %v", err)
	}
	e.balance(espacio.Person(ana.ID))
	if e.jig.land("ana-app", mb) {
		t.Fatal("en el tope no entra contenido")
	}
	if !e.jig.land("ana-app", 0) {
		t.Fatal("un `land` que solo borra tiene que entrar")
	}
	if why := e.svc.Explain(context.Background(), org.ID, ana.ID, 0); !strings.Contains(why, "No es por tu cuenta") {
		t.Fatalf("aviso: %q", why)
	}
	ov, err := e.svc.Overview(context.Background(), espacio.Person(ana.ID))
	if err != nil || ov.Used() != 5*mb {
		t.Fatalf("leer lo que ocupa: %+v %v", ov, err)
	}
	e.exec("DELETE FROM release_attachments")
	if err := e.attach(org, rel, mb); err != nil {
		t.Fatalf("tras borrar vuelve a caber: %v", err)
	}
}
