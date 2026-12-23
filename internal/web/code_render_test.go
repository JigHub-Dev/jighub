package web

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// La autoría pendiente deja un contenedor que htmx sondea; lista, uno que ya no sondea.
func TestFileBodyPollsWhileBlameIsPending(t *testing.T) {
	l := codeLinks{Base: "/e/p", Tx: 5}
	vm := FileVM{L: l, Ref: RefInfo{Tx: 5, Tip: 5}, Path: "a.go", Name: "a.go", Kind: KindText, Lines: []string{"package a", ""}, NLines: 2, Chunks: 1, Cols: 9, BState: BlameWaiting}
	vm.Proj = &ProjectRef{} // la vista lo pide para data-base
	vm.BPoll = vm.pollURL()
	var buf bytes.Buffer
	if err := fileBody(vm).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`hx-get="/e/p/archivo/@5/a.go?intento=1&amp;parcial=1"`, `hx-trigger="load delay:50ms"`, "Calculando quién escribió cada línea", `id="L2"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	vm.BState, vm.BPoll = BlameFailed, ""
	vm.BNote = "nota"
	buf.Reset()
	_ = fileBody(vm).Render(context.Background(), &buf)
	if strings.Contains(buf.String(), "hx-get") {
		t.Error("sin autoría pendiente no debe sondear")
	}
}

func TestWaitingGivesUpAfterManyTries(t *testing.T) {
	vm := FileVM{L: codeLinks{Base: "/e/p", Tx: 1}, Path: "a.go", Tries: 30}
	vm.waiting()
	if vm.BState != BlameFailed || vm.BPoll != "" {
		t.Errorf("tras 30 intentos debe rendirse: %s %q", vm.BState, vm.BPoll)
	}
	vm = FileVM{L: codeLinks{Base: "/e/p", Tx: 1}, Path: "a.go", Tries: 2}
	vm.waiting()
	if vm.BState != BlameWaiting || !strings.Contains(vm.BPoll, "intento=3") {
		t.Errorf("debe seguir sondeando: %s %q", vm.BState, vm.BPoll)
	}
}
