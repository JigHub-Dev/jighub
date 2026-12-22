package conv_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/md"
	"jighub/internal/pintor"
)

// caido instala un pintor que siempre falla: su proceso sale sin contestar.
func caido(t *testing.T) {
	t.Helper()
	p := pintor.Start("/usr/bin/false")
	pintor.Install(p)
	t.Cleanup(func() {
		pintor.Install(nil)
		p.Close()
	})
}

// Con el pintor caído no se enseña ninguna referencia a un proyecto que quien mira no lee.
func TestPintorCaidoNoEnsenaReferenciasPrivadas(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), func(context.Context, uuid.UUID) bool { return false })
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	if err := e.svc.AddLink(all, sub, ana, "relates", "acuario@2"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira acuario@2"}); err != nil {
		t.Fatal(err)
	}
	caido(t)
	cv, err := e.svc.Load(none, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	events, threads := 0, 0
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "linked" {
			events++
			if en.Event.Data["target"] != nil || en.Event.Data["hidden"] != true {
				t.Errorf("el destino privado debe quedar oculto: %v", en.Event.Data)
			}
		}
		if en.Thread != nil {
			threads++
			if strings.Contains(en.Thread.Root.HTML, "/equipo/acuario/") {
				t.Errorf("sin pintor no puede salir un enlace privado: %s", en.Thread.Root.HTML)
			}
		}
	}
	if events != 1 || threads != 1 {
		t.Fatalf("faltan el evento del enlace o el comentario: %d eventos, %d hilos", events, threads)
	}
}

// Con el pintor caído no se escribe nada y lo que había se queda como estaba.
func TestPintorCaidoNoCambiaNada(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	target := conv.Subject{Project: conv.Project{ID: e.other(t), OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: "acuario"}, Kind: "land", Key: "2"}
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira acuario@2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetDescription(all, sub, ana, "describe acuario@1"); err != nil {
		t.Fatal(err)
	}
	lines := func() int {
		cv, err := e.svc.Load(all, sub, conv.Viewer{})
		if err != nil {
			t.Fatal(err)
		}
		return len(cv.Entries)
	}
	before := lines()
	caido(t)

	_, errAdd := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "otro acuario@3"})
	_, errEdit := e.svc.EditComment(all, c.ID, ana, "cambiado, ver acuario@4")
	for what, err := range map[string]error{
		"comentar":   errAdd,
		"editar":     errEdit,
		"describir":  e.svc.SetDescription(all, sub, ana, "otra cosa, acuario@5"),
		"enlazar":    e.svc.AddLink(all, sub, ana, "relates", "acuario@2"),
		"del agente": e.svc.SyncSourceRefs(all, sub, "acuario@5"),
	} {
		if !errors.Is(err, md.ErrUnavailable) {
			t.Errorf("%s: se esperaba md.ErrUnavailable, fue %v", what, err)
		}
	}

	pintor.Install(nil) // para leer lo que quedó
	if got := lines(); got != before {
		t.Errorf("no debía escribirse nada: %d entradas, eran %d", got, before)
	}
	cv, err := e.svc.Load(all, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range cv.Entries {
		if en.Thread != nil && en.Thread.Root.ID == c.ID && en.Thread.Root.Raw != "mira acuario@2" {
			t.Errorf("el comentario no debía cambiar: %q", en.Thread.Root.Raw)
		}
	}
	if seen, err := e.svc.Load(all, target, conv.Viewer{}); err != nil || len(seen.Entries) == 0 {
		t.Errorf("la referencia que había debe seguir: %v %+v", err, seen.Entries)
	}
}

// Una referencia con otra organización delante no se busca en la propia, aunque allí haya un proyecto con ese nombre.
func TestEventoDeEnlaceConOtraOrganizacion(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	if err := e.svc.RecordEvent(all, sub, conv.User(e.ana.ID, "ana"), "linked", map[string]any{"rel": "relates", "target": "otra/acuario#2"}); err != nil {
		t.Fatal(err)
	}
	cv, err := e.svc.Load(all, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "linked" {
			if en.Event.Data["target"] != nil || en.Event.Data["hidden"] != true {
				t.Errorf("la referencia a otra organización debe quedar oculta: %v", en.Event.Data)
			}
			return
		}
	}
	t.Fatal("falta el evento")
}
