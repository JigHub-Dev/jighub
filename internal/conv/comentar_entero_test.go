package conv_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
)

// Un comentario sobre un archivo entero es un hilo más del diff: cuenta, se resuelve y entra en una revisión por lotes.
func TestComentarUnArchivoEntero(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")

	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "sobra este archivo", Anchor: conv.FileAnchor(3, "a.go")})
	if err != nil {
		t.Fatal(err)
	}
	if c.AnchorPath == nil || *c.AnchorPath != "a.go" || c.AnchorLine == nil || *c.AnchorLine != 0 || c.AnchorSide == nil || *c.AnchorSide != "new" || c.AnchorStart != nil {
		t.Fatalf("ancla guardada: %+v", c)
	}
	got, err := e.svc.Load(ctx, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 1 || got.OpenLines != 1 || !got.Lines[0].Root.Anchor.WholeFile() {
		t.Fatalf("no sale entre los hilos del diff: %+v", got)
	}
	if err := e.svc.SetResolved(ctx, c.ID, true, ana); err != nil {
		t.Fatal(err)
	}

	for que, a := range map[string]conv.Anchor{
		"rango sin línea":    {Path: "a.go", Side: "new", Start: 1},
		"contexto sin línea": {Path: "a.go", Side: "new", Ctx: []conv.CtxLine{{Op: "+", New: 1, Text: "x", Sel: true}}},
		"línea negativa":     {Path: "a.go", Side: "new", Line: -1},
		"sin archivo":        {Side: "new"},
	} {
		if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "x", Anchor: &a}); !errors.Is(err, conv.ErrBadAnchor) {
			t.Errorf("%s: %v", que, err)
		}
	}

	if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "y este", Anchor: conv.FileAnchor(3, "b.go"), Pending: true}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.PublishPending(ctx, sub, ana, conv.Batch{State: "comment"}); err != nil || n != 1 {
		t.Fatalf("enviar la revisión: %d %v", n, err)
	}
}
