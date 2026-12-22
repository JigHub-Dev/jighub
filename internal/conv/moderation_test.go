package conv_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

func TestHideCommentMasksTextForNonModerators(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	c, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "compra mi producto secreto-xyz"})
	if err != nil {
		t.Fatal(err)
	}
	reply, _ := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "esto es spam", ThreadID: &c.ID})
	if _, _, err := e.svc.HideComment(ctx, c.ID, ana, "inventado"); !errors.Is(err, conv.ErrBadReason) {
		t.Fatalf("un motivo fuera de la lista no vale: %v", err)
	}
	_, changed, err := e.svc.HideComment(ctx, c.ID, ana, "spam")
	if err != nil || !changed {
		t.Fatalf("ocultar: %v %v", changed, err)
	}
	if _, changed, _ := e.svc.HideComment(ctx, c.ID, ana, "abuso"); changed {
		t.Error("ocultar dos veces no cambia nada")
	}

	root := func(v conv.Viewer) conv.Comment {
		cv, err := e.svc.Load(ctx, sub, v)
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range cv.Entries {
			if en.Thread != nil && en.Thread.Root.ID == c.ID {
				return en.Thread.Root
			}
		}
		t.Fatal("el hilo no aparece")
		return conv.Comment{}
	}
	// Nadie que no modere recibe el texto ni el motivo: ni el público, ni la propia autora.
	for name, v := range map[string]conv.Viewer{"anónimo": {}, "autor": {UserID: &e.beto.ID}, "con permisos pero sin moderar": {UserID: &e.ana.ID, Admin: true}} {
		got := root(v)
		if got.Hidden == nil || got.HTML != "" || got.Raw != "" || got.Hidden.Reason != "" || got.Hidden.By != "" || got.CanEdit || len(got.Reactions) != 0 {
			t.Errorf("%s: lo oculto no debe salir del servidor: %+v", name, got)
		}
	}
	got := root(conv.Viewer{UserID: &e.ana.ID, Admin: true, Moderator: true})
	if got.Hidden == nil || got.Hidden.Reason != "spam" || got.Hidden.By != "ana" || !strings.Contains(got.HTML, "secreto-xyz") {
		t.Errorf("quien modera ve el texto y el motivo: %+v", got)
	}
	// La respuesta no se oculta con la raíz.
	cv, _ := e.svc.Load(ctx, sub, conv.Viewer{})
	for _, en := range cv.Entries {
		if en.Thread != nil && en.Thread.Root.ID == c.ID {
			if len(en.Thread.Replies) != 1 || en.Thread.Replies[0].ID != reply.ID || en.Thread.Replies[0].Hidden != nil {
				t.Errorf("la respuesta sigue visible: %+v", en.Thread.Replies)
			}
		}
	}
	// Restaurar.
	prev, err := e.svc.ShowComment(ctx, c.ID, uuid.Nil)
	if err != nil || prev == nil || prev.Reason != "spam" {
		t.Fatalf("restaurar: %+v %v", prev, err)
	}
	if got := root(conv.Viewer{}); got.Hidden != nil || !strings.Contains(got.HTML, "secreto-xyz") {
		t.Errorf("restaurado lo ven todos: %+v", got)
	}
	if prev, _ := e.svc.ShowComment(ctx, c.ID, uuid.Nil); prev != nil {
		t.Error("no había nada que restaurar")
	}
}

func TestLockSubjectBlocksCommentsExceptModerators(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "2"}
	other := conv.Subject{Project: e.proj, Kind: "land", Key: "4"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	first, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "antes del bloqueo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.LockSubject(ctx, sub, ana, "inventado"); !errors.Is(err, conv.ErrBadReason) {
		t.Fatalf("motivo inválido: %v", err)
	}
	if err := e.svc.LockSubject(ctx, sub, ana, "acalorado"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.LockSubject(ctx, sub, ana, "resuelto"); err != nil { // bloquear otra vez cambia el motivo
		t.Fatal(err)
	}
	lk, _ := e.svc.LockOf(ctx, sub)
	if lk == nil || lk.Reason != "resuelto" || lk.By != "ana" {
		t.Fatalf("bloqueo = %+v", lk)
	}
	if err := e.svc.SetResolved(ctx, first.ID, true, beto); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("en bloqueado no se resuelven hilos: %v", err)
	}
	if err := e.svc.SetResolved(conv.WithModerator(ctx), first.ID, true, ana); err != nil {
		t.Fatalf("quien modera sí: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "después"}); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("beto no comenta en un hilo bloqueado: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "respuesta", ThreadID: &first.ID}); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("ni responde: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, other, beto, conv.CommentInput{Body: "en otro cambio"}); err != nil {
		t.Fatalf("el bloqueo es de un solo hilo: %v", err)
	}
	if _, err := e.svc.AddComment(conv.WithModerator(ctx), sub, ana, conv.CommentInput{Body: "aviso de quien mantiene"}); err != nil {
		t.Fatalf("quien modera sí comenta: %v", err)
	}
	cv, _ := e.svc.Load(ctx, sub, conv.Viewer{})
	if cv.Lock == nil || cv.Lock.Reason != "resuelto" {
		t.Errorf("la conversación dice que está bloqueada: %+v", cv.Lock)
	}
	var kinds []string
	for _, en := range cv.Entries {
		if en.Event != nil {
			kinds = append(kinds, en.Event.Kind)
		}
	}
	if len(kinds) != 3 || kinds[0] != "locked" { // bloqueo del hilo, del objeto y el hilo resuelto por quien modera
		t.Errorf("la línea de tiempo registra el bloqueo: %v", kinds)
	}
	if was, err := e.svc.UnlockSubject(ctx, sub, ana); err != nil || !was {
		t.Fatalf("desbloquear: %v %v", was, err)
	}
	if was, _ := e.svc.UnlockSubject(ctx, sub, ana); was {
		t.Error("ya estaba abierto")
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "ya se puede"}); err != nil {
		t.Fatalf("desbloqueado comenta: %v", err)
	}
}

// Una conversación bloqueada no admite reacciones nuevas, tampoco a la descripción; quitar la propia sí.
func TestReaccionesConElHiloBloqueado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "2"}
	ana := conv.User(e.ana.ID, "ana")
	desc, err := e.svc.EnsureDescriptionID(ctx, sub)
	if err != nil {
		t.Fatal(err)
	}
	if on, err := e.svc.ToggleReaction(ctx, desc, e.beto.ID, "+1"); err != nil || !on {
		t.Fatalf("antes del bloqueo: %v %v", on, err)
	}
	if err := e.svc.LockSubject(ctx, sub, ana, "acalorado"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ToggleReaction(ctx, desc, e.beto.ID, "cohete"); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("poner a la descripción con el hilo bloqueado: %v", err)
	}
	if _, err := e.svc.SetReaction(ctx, desc, e.beto.ID, "cohete", true); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("igual por SetReaction: %v", err)
	}
	if on, err := e.svc.ToggleReaction(ctx, desc, e.beto.ID, "+1"); err != nil || on {
		t.Fatalf("quitar la propia sí: %v %v", on, err)
	}
	if on, err := e.svc.ToggleReaction(conv.WithModerator(ctx), desc, e.ana.ID, "+1"); err != nil || !on {
		t.Fatalf("quien modera sí reacciona: %v %v", on, err)
	}
}
