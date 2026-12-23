package trunks_test

import (
	"context"
	"testing"

	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Los nombres son los de los eventos de webhook: cambiarlos deja sin avisos a quien ya los marcó.
func TestNombresDeLosAvisosDeTroncos(t *testing.T) {
	for got, want := range map[string]string{
		trunks.TrunkCreated: "trunk.created", trunks.TrunkClosed: "trunk.closed",
		trunks.MarkerCreated: "marker.created", trunks.MarkerMoved: "marker.moved", trunks.MarkerDeleted: "marker.deleted",
	} {
		if got != want {
			t.Errorf("aviso %q, quería %q", got, want)
		}
	}
}

// Cada cambio hecho avisa una vez, con su tronco; lo que jig rechaza no avisa.
func TestAvisaDeTroncosYMarcadores(t *testing.T) {
	s, p := setup(t, &fakeJig{})
	var got []trunks.Change
	s.OnChange = func(_ context.Context, _ store.Project, by string, c trunks.Change) {
		if by != "ana" {
			t.Errorf("avisa como %q", by)
		}
		got = append(got, c)
	}
	ctx := context.Background()
	who := trunks.Actor{Kind: "user", Name: "ana"}
	if err := s.Create(ctx, p, who, trunks.CreateInput{Name: "v1", Purpose: "arreglos de la 1.x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, p, who, "v1", "ya salió", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, p, who, "v1", "otra vez", ""); err == nil {
		t.Fatal("cerrar un tronco cerrado no falla")
	}
	if len(got) != 2 || got[0].Type != trunks.TrunkCreated || got[1].Type != trunks.TrunkClosed || got[1].Name != "v1" || got[1].Reason != "ya salió" {
		t.Fatalf("avisos: %+v", got)
	}
}
