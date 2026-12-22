package conv_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/store"
)

func TestToggleTask(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "2"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	body := "Pendientes con @beto:\n\n- [ ] uno\n- [x] dos\n- [ ] tres\n\n```\n- [ ] no cuenta\n```"
	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	load := func(viewer conv.Viewer) conv.Comment {
		t.Helper()
		cv, err := e.svc.Load(ctx, sub, viewer)
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range cv.Entries {
			if en.Thread != nil && en.Thread.Root.ID == c.ID {
				return en.Thread.Root
			}
		}
		t.Fatal("no está el comentario")
		return conv.Comment{}
	}

	// Quien puede editar recibe botones y el formulario; quien no, casillas de solo lectura. Las dos cuentan 1 de 3.
	got := load(conv.Viewer{UserID: &e.ana.ID})
	if got.Tasks.Done != 1 || got.Tasks.Total != 3 {
		t.Fatalf("tareas = %+v", got.Tasks)
	}
	form := `id="` + conv.TaskFormID(c.ID) + `" method="post" action="/equipo/jighub/comentarios/` + c.ID.String() + `/tarea"`
	if !strings.Contains(got.HTML, form) || strings.Count(got.HTML, `class="casilla"`) != 3 || !strings.Contains(got.HTML, `name="rev" value="`) {
		t.Errorf("html de quien edita: %s", got.HTML)
	}
	ro := load(conv.Viewer{UserID: &e.beto.ID})
	if strings.Contains(ro.HTML, "<form") || strings.Contains(ro.HTML, "casilla") || !strings.Contains(ro.HTML, `type="checkbox"`) || ro.Tasks.Total != 3 {
		t.Errorf("html de solo lectura: %s", ro.HTML)
	}

	// Alternar la segunda casilla cambia solo ese carácter, guarda el historial y no vuelve a avisar a beto.
	if _, err := e.svc.ToggleTask(ctx, c.ID, ana, 2, got.Rev); err != nil {
		t.Fatal(err)
	}
	after, _ := e.svc.Comment(ctx, c.ID)
	if want := strings.Replace(body, "- [x] dos", "- [ ] dos", 1); after.Body != want {
		t.Fatalf("texto = %q", after.Body)
	}
	hist, _ := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if len(hist) != 1 || hist[0].Raw != body || hist[0].By != "ana" {
		t.Fatalf("historial = %+v", hist)
	}
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if len(notes) != 1 {
		t.Fatalf("avisos de beto = %d", len(notes))
	}

	// Con la revisión vieja no toca nada: el clic sobre una página desactualizada no marca otra casilla.
	if _, err := e.svc.ToggleTask(ctx, c.ID, ana, 1, got.Rev); !errors.Is(err, conv.ErrStale) {
		t.Fatalf("revisión vieja: %v", err)
	}
	cur := load(conv.Viewer{UserID: &e.ana.ID})
	if _, err := e.svc.ToggleTask(ctx, c.ID, ana, 9, cur.Rev); !errors.Is(err, conv.ErrBadTask) {
		t.Fatalf("casilla inexistente: %v", err)
	}
	if _, err := e.svc.ToggleTask(ctx, c.ID, ana, 4, cur.Rev); !errors.Is(err, conv.ErrBadTask) {
		t.Fatalf("la del bloque de código no cuenta: %v", err)
	}
	if again, _ := e.svc.Comment(ctx, c.ID); again.Body != after.Body || again.Rev != after.Rev {
		t.Fatal("un error no debe cambiar el texto")
	}

	// Dos clics a la vez con la misma revisión: uno gana y el otro recibe ErrStale.
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = e.svc.ToggleTask(ctx, c.ID, ana, 1, cur.Rev)
		}()
	}
	wg.Wait()
	if (results[0] == nil) == (results[1] == nil) {
		t.Fatalf("exactamente uno debía ganar: %v / %v", results[0], results[1])
	}

	// Un comentario borrado no se puede marcar.
	if err := e.svc.DeleteComment(ctx, c.ID, ana); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ToggleTask(ctx, c.ID, ana, 1, 99); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("borrado: %v", err)
	}
	_ = beto
}

func TestDescriptionTasks(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	if err := e.svc.SetDescription(ctx, sub, ana, "Plan:\n- [x] a\n- [ ] b\n- [ ] c"); err != nil {
		t.Fatal(err)
	}
	// Quien puede reescribir la descripción (aunque no la haya escrito) puede marcar sus casillas.
	cv, _ := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.beto.ID, EditsDescription: true})
	d := cv.Description
	if d.Tasks.Done != 1 || d.Tasks.Total != 3 || !d.CanEdit || !strings.Contains(d.HTML, `form="`+conv.TaskFormID(cv.DescID)+`"`) {
		t.Fatalf("descripción: %+v %s", d.Tasks, d.HTML)
	}
	cv, _ = e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.beto.ID})
	if cv.Description.CanEdit || strings.Contains(cv.Description.HTML, "<form") {
		t.Fatal("sin permiso no hay botones")
	}
	if _, err := e.svc.ToggleTask(ctx, cv.DescID, conv.User(e.beto.ID, "beto"), 3, d.Rev); err != nil {
		t.Fatal(err)
	}
	cv, _ = e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if cv.Description.Raw != "Plan:\n- [x] a\n- [ ] b\n- [x] c" || cv.Description.Tasks.Done != 2 {
		t.Fatalf("descripción tras marcar: %q %+v", cv.Description.Raw, cv.Description.Tasks)
	}
	// El texto marcado conserva el resto de la descripción y el historial guarda el anterior.
	hist, _ := e.svc.History(ctx, cv.DescID, e.proj, conv.Viewer{Moderator: true})
	if len(hist) != 1 || hist[0].Raw != "Plan:\n- [x] a\n- [ ] b\n- [ ] c" {
		t.Fatalf("historial = %+v", hist)
	}
}
