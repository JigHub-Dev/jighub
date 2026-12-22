package espacio_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/espacio"
)

const holgura = 64 << 10

// Con la instalación en su tope entra un arreglo pequeño y un borrado, no contenido grande, y la holgura no se acumula por
// muchas vueltas que dé el reparto.
func TestEnElTopeEntraUnArregloPequeno(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total, e.svc.SmallRoom = 5*mb, holgura
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	e.jig.land("ana-app", mb)
	if err := e.attach(org, rel, 4*mb); err != nil {
		t.Fatalf("cabe justo: %v", err)
	}
	e.balance(espacio.Person(ana.ID))
	if e.jig.land("ana-app", mb) {
		t.Fatal("en el tope no entra contenido")
	}
	if !e.jig.land("ana-app", 4096) {
		t.Fatal("un arreglo de pocas líneas tiene que entrar")
	}
	for range 20 {
		e.balance(espacio.Person(ana.ID))
		e.jig.land("ana-app", 4096)
	}
	if bytes, _ := e.jig.total("ana-app"); bytes > mb+holgura {
		t.Fatalf("la holgura se acumuló: %d", bytes)
	}
	if !e.jig.land("ana-app", 0) {
		t.Fatal("un `land` que solo borra tiene que entrar")
	}
}

// Con el disco casi lleno el reparto baja los topes a lo que se ocupa (más la holgura), también sin tope de instalación, y al
// recuperarse vuelven.
func TestConElDiscoCasiLlenoNoSeDejaCrecer(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	e := newEnv(t, 100)
	e.svc.SmallRoom = holgura
	org := e.org("ana", "gratis", e.person("ana"))
	e.project(org, "app")
	e.jig.land("ana-app", mb)
	sweep := func() {
		t.Helper()
		if err := e.svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	sweep()
	if e.jig.land("ana-app", mb) {
		t.Fatal("con el disco casi lleno no entra contenido")
	}
	if !e.jig.land("ana-app", 4096) || !e.jig.land("ana-app", -4096) {
		t.Fatal("un arreglo pequeño y un borrado entran")
	}
	authz.WatchDiskFile("")
	sweep()
	if !e.jig.land("ana-app", mb) {
		t.Fatal("al recuperarse el disco vuelve a caber")
	}
}

// El disco real y los proyectos de jigd avisan a quien administra al 80 %, una vez, y se rearman al bajar.
func TestAvisosDeDiscoYDeProyectos(t *testing.T) {
	e := newEnv(t, 100)
	admin := e.person("raiz")
	e.exec("UPDATE users SET is_instance_admin = true WHERE id = $1", admin.ID)
	pct := 79
	e.svc.DiskUsed = func() (int, error) { return pct, nil }
	e.svc.MaxProjects = 5
	sweep := func(mails int) {
		t.Helper()
		if err := e.svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(e.mail.sent) != mails {
			t.Fatalf("disco al %d %%: quería %d correos, hay %+v", pct, mails, e.mail.sent)
		}
	}
	sweep(0)
	pct = 80
	sweep(1)
	sweep(1)
	pct = 70
	sweep(1)
	pct = 81
	sweep(2)
	org := e.org("ana", "gratis", e.person("ana"))
	for _, slug := range []string{"uno", "dos", "tres"} {
		e.project(org, slug)
	}
	sweep(2)
	e.project(org, "cuatro")
	sweep(3)
	sweep(3)
}
