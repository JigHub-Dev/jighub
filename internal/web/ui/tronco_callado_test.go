package ui

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// En una lista que ya dice arriba que nada está probado, la fila solo marca lo que se sale de lo normal, y la tarea lleva a su
// pedido.
func TestTrunkRowCalmAndRequest(t *testing.T) {
	draw := func(r TrunkRowProps) string {
		var b bytes.Buffer
		if err := TrunkRow(r).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	usual := draw(TrunkRowProps{Tx: 7, State: "sin-probar", Task: "arreglo", Request: "/o/p/pedido/3"})
	loud := draw(TrunkRowProps{Tx: 7, State: "sin-probar"})
	if strings.Contains(draw(TrunkRowProps{Tx: 7, State: "sin-probar", Calm: true}), "pill") || !strings.Contains(loud, "pill") {
		t.Error("Calm debe callar solo lo normal")
	}
	if !strings.Contains(draw(TrunkRowProps{Tx: 7, State: "revertido", Calm: true}), "pill") {
		t.Error("lo revertido se dice siempre")
	}
	if !strings.Contains(usual, `href="/o/p/pedido/3"`) {
		t.Errorf("la tarea no lleva al pedido: %s", usual)
	}
}
