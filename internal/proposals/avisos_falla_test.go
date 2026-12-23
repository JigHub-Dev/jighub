package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Cuando el tronco cambia lo que toca una propuesta abierta, quien la subió se entera sin volver a mirarla: un aviso, y solo uno
// por versión aunque el tronco siga avanzando.
func TestAvisoPropuestaQueDejaDeEntrar(t *testing.T) {
	e := newAvisosEnv(t)
	if _, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Cambia el README", Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# app\n\nhola\n")}}}); err != nil {
		t.Fatal(err)
	}
	broken := func() (n int) {
		for _, r := range e.inbox(t, e.ana) {
			if strings.Contains(r.Title, "#1 ya no entra limpia en el tronco: Cambia el README") {
				n++
				if r.Href != "/equipo/app/propuestas/1" {
					t.Fatalf("enlace: %q", r.Href)
				}
			}
		}
		return n
	}
	if _, err := e.svc.RefreshChecks(e.ctx, e.p); err != nil {
		t.Fatal(err)
	}
	if broken() != 0 {
		t.Fatal("entra limpia: no se avisa")
	}
	for i, content := range []string{"# otra cosa\n", "# y otra más\n"} {
		e.fj.seed("app", map[string]string{"README.md": content})
		if _, err := e.svc.RefreshChecks(e.ctx, e.p); err != nil {
			t.Fatal(err)
		}
		if broken() != 1 {
			t.Fatalf("tras el avance %d, un solo aviso: %+v", i+1, e.inbox(t, e.ana))
		}
	}
}

// Quien aprobó correr las pruebas de una propuesta de fuera se entera de que la versión nueva vuelve a esperarle.
func TestAvisoPruebasOtraVez(t *testing.T) {
	e := newTrunkEnv(t)
	e.svc.SetHub(notify.New(e.q, nil, nil))
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	asked := func() (n int) {
		rows, err := e.q.ListInbox(e.ctx, store.ListInboxParams{UserID: e.carmen.ID, MaxFilas: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if strings.Contains(r.Title, "vuelve a esperar que apruebes") {
				n++
			}
		}
		return n
	}
	upload := func(n int, content string) proposals.Proposal {
		t.Helper()
		pr, err := e.svc.AddRevision(e.ctx, e.p, eva, n, proposals.Input{Files: []proposals.FileInput{{Path: "nuevo.txt", Content: []byte(content)}}})
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	pr, err := e.svc.Create(e.ctx, e.p, eva, proposals.Input{Title: "De fuera", Files: []proposals.FileInput{{Path: "nuevo.txt", Content: []byte("uno\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	upload(pr.Number, "dos\n")
	if asked() != 0 {
		t.Fatal("avisó sin que nadie hubiera aprobado")
	}
	if err := e.svc.ApproveChecks(e.ctx, e.p, e.carmen, pr.Number, 2); err != nil {
		t.Fatal(err)
	}
	upload(pr.Number, "tres\n")
	upload(pr.Number, "cuatro\n")
	if got := asked(); got != 1 {
		t.Fatalf("avisos = %d, se avisa una vez a quien había aprobado", got)
	}
}
