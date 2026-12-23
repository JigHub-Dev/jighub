package trunks_test

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

type historyFake struct{ *fakeJig }

func (historyFake) MarkHistory(context.Context, string, string) ([]jigd.MarkEvent, error) {
	return []jigd.MarkEvent{{Op: "create", Tx: 3, By: "ana"}, {Op: "move", Tx: 9, From: 3, By: "beto", Reason: "sale"}}, nil
}

func TestHistoriaDeUnMarcador(t *testing.T) {
	s, p := setup(t, historyFake{&fakeJig{}})
	h, more, err := s.MarkerHistory(context.Background(), p, "produccion")
	if err != nil || more || len(h) != 2 || h[0].Op != "move" || h[1].Op != "create" {
		t.Fatalf("la más nueva primero: %+v %v %v", h, more, err)
	}
	s, p = setup(t, &fakeJig{})
	if h, _, err := s.MarkerHistory(context.Background(), p, "produccion"); err != nil || h != nil {
		t.Fatalf("sin historia en jig: %+v %v", h, err)
	}
}
