package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

// fillHeavy deja sin sitio el fondo de las peticiones; la función lo devuelve.
func fillHeavy(t *testing.T) func() {
	t.Helper()
	total := tope.Heavy.Total()
	tope.Heavy.SetTotal(tope.MinTotal) // 144 MiB para las peticiones, 64 por cuenta
	t.Cleanup(func() { tope.Heavy.SetTotal(total) })
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond)) // sin sitio se contesta igual, sin la cola de verdad
	var held []func()
	for _, n := range []int64{64 << 20, 64 << 20, 16 << 20} {
		who := authz.Actor{ID: uuid.New()}
		_, release, err := tope.Heavy.Reserve(authz.WithActor(context.Background(), func() authz.Actor { return who }), n)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, release)
	}
	return func() {
		for _, release := range held {
			release()
		}
	}
}

// Una conversación larga aparta memoria antes de traerse, también sin sesión; una corta y la ficha del cambio no dependen de
// que haya sitio, y un comentario ya guardado no acaba en 503.
func TestConversacionLargaSinSitio(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.seedTrunk(t, f.pub, 2)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	for _, body := range []string{`{"title":"largo"}`, `{"title":"corto"}`} {
		if code, obj, _ := f.send("POST", trunkBase+"/issues", maint, body); code != http.StatusCreated {
			t.Fatalf("issue: %d %v", code, obj)
		}
	}
	long := strings.Repeat("a", conv.MaxBody)
	for range 4 {
		for path, body := range map[string]string{
			"/issues/1/comments":  `{"body":"` + long + `"}`,
			"/changes/2/comments": `{"body":"` + long + `"}`,
			"/changes/2/reviews":  `{"state":"concern","body":"` + long + `"}`,
		} {
			if code, obj, _ := f.send("POST", trunkBase+path, maint, body); code != http.StatusCreated {
				t.Fatalf("%s: %d %v", path, code, obj)
			}
		}
	}
	if code, obj, _ := f.send("POST", trunkBase+"/issues/2/comments", maint, `{"body":"breve"}`); code != http.StatusCreated {
		t.Fatalf("comentario breve: %d %v", code, obj)
	}
	// Un hilo que pesa de por sí: releerlo tras responder pide sitio.
	code, root, _ := f.send("POST", trunkBase+"/changes/2/comments", maint, `{"body":"`+long+`"}`)
	if code != http.StatusCreated {
		t.Fatalf("hilo largo: %d %v", code, root)
	}
	thread, _ := root["id"].(string)
	for range 3 {
		if code, obj, _ := f.send("POST", trunkBase+"/changes/2/comments", maint, `{"body":"`+long+`","thread_id":"`+thread+`"}`); code != http.StatusCreated {
			t.Fatalf("respuesta larga: %d %v", code, obj)
		}
	}

	free := fillHeavy(t)
	big := []string{"/issues/1", "/changes/2/comments", "/changes/2/reviews"}
	for _, p := range big {
		code, obj, _, h := f.get(trunkBase+p, "")
		if code != http.StatusServiceUnavailable || errCode(obj) != "server_busy" || h.Get("Retry-After") == "" {
			t.Errorf("%s sin sitio: %d %v %v", p, code, obj, h)
		}
	}
	// Una página de un solo comentario es pequeña aunque la conversación sea larga.
	for _, p := range []string{"/issues/2", "/changes/2", "/issues/1?limit=1", "/changes/2/comments?limit=1"} {
		if code, obj, _, _ := f.get(trunkBase+p, ""); code != http.StatusOK {
			t.Errorf("%s sin sitio: %d %v", p, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", trunkBase+"/changes/2/comments", maint, `{"body":"ya guardado","thread_id":"`+thread+`"}`); code != http.StatusCreated || obj["id"] == nil || obj["comments"] != nil {
		t.Errorf("comentar sin sitio: %d %v", code, obj)
	}
	free()
	for _, p := range big {
		if code, obj, _, _ := f.get(trunkBase+p, ""); code != http.StatusOK {
			t.Errorf("%s con sitio: %d %v", p, code, obj)
		}
	}
}

// La ficha de un cambio trae solo su descripción: si está oculta, no sale.
func TestDescripcionOcultaNoSale(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.pub, 2)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, obj, _ := f.send("PUT", trunkBase+"/changes/2/description", land, `{"body":"texto que se oculta"}`); code != http.StatusOK {
		t.Fatalf("describir: %d %v", code, obj)
	}
	if _, obj, _, _ := f.get(trunkBase+"/changes/2", ""); obj["description"] != "texto que se oculta" {
		t.Fatalf("antes: %v", obj)
	}
	d, err := f.q.GetDescription(context.Background(), store.GetDescriptionParams{ProjectID: f.pub.ID, SubjectKind: "land", SubjectKey: "2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := conv.New(f.pool, f.q).HideComment(context.Background(), d.ID, conv.User(f.ana.ID, "ana"), conv.HideReasons[0].Key); err != nil {
		t.Fatal(err)
	}
	if code, obj, _, _ := f.get(trunkBase+"/changes/2", ""); code != http.StatusOK || obj["description"] != nil {
		t.Fatalf("oculta: %d %v", code, obj)
	}
}

// Las listas de versiones no traen las notas ni los resúmenes.
func TestListaDeVersionesSinNotas(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", trunkBase+"/releases", maint, `{"tag":"v0.1","title":"Primera","notes":"Notas largas.","tx":4}`); code != http.StatusCreated {
		t.Fatalf("crear: %d %v", code, o)
	}
	svc := releases.New(f.q, relJig{}, trunks.New(f.q, &markJig{max: 4}), nil, t.TempDir())
	heads, err := svc.Heads(context.Background(), f.pub.ID, true)
	if err != nil || len(heads) != 1 {
		t.Fatalf("lista: %v %v", heads, err)
	}
	if h := heads[0]; h.Tag != "v0.1" || h.Title != "Primera" || h.Tx != 4 || !h.Draft || h.NotesMD != "" || h.Summary.Total != 0 {
		t.Fatalf("cabecera: %+v", h)
	}
}
