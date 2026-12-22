package tope

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Lo pequeño y lo que pasa a disco llegan iguales, y al soltarlo no queda sitio ocupado ni archivo.
func TestReceive(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, spoolPattern+"resto"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetSpool(dir, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { bodies.dir = "" }()
	for _, size := range []int{0, 100, bodyInMemory, bodyInMemory + 1, 3 * bodyInMemory} {
		want := bytes.Repeat([]byte("a"), size)
		b, err := Receive(context.Background(), httptest.NewRecorder(), int64(size), bytes.NewReader(want))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(b)
		if err != nil || b.Size != int64(size) || !bytes.Equal(got, want) {
			t.Fatalf("%d: tamaño %d, leídos %d, %v", size, b.Size, len(got), err)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 || bodies.memory != 0 || bodies.disk != 0 || bodies.big != 0 || len(bodies.bigBy) != 0 || len(bodies.smallBy) != 0 || len(bodies.memoryBy) != 0 || len(bodies.diskBy) != 0 {
		t.Fatalf("quedó %v, memoria %d, disco %d, grandes %d", left, bodies.memory, bodies.disk, bodies.big)
	}
}

// Una cuenta no junta más de dos cuerpos grandes en recepción, ni el servidor más de dieciséis; lo demás se niega sin leerlo.
func TestReceptionHasLimits(t *testing.T) {
	var held []func()
	defer func() {
		for _, done := range held {
			done()
		}
	}()
	full := func(who uuid.UUID, n int64) bool {
		s, err := admit(who, who, false, n)
		if err == nil {
			held = append(held, s.done)
			return false
		}
		var mem *MemoryError
		if !errors.As(err, &mem) || mem.TooBig {
			t.Fatal(err)
		}
		return true
	}
	ana := uuid.New()
	if full(ana, 12<<20) || full(ana, 12<<20) || !full(ana, 12<<20) {
		t.Fatal("dos grandes por cuenta")
	}
	for range bigBodies - 2 {
		if full(uuid.New(), 1<<20) {
			t.Fatal("caben dieciséis")
		}
	}
	if !full(uuid.New(), 1<<20) {
		t.Fatal("no cabe el diecisiete")
	}
	r := &spyReader{}
	if _, err := Receive(context.Background(), httptest.NewRecorder(), 1<<20, r); err == nil || r.read {
		t.Fatalf("lleno: %v, leyó %v", err, r.read)
	}
}

// Cincuenta agentes de una misma persona mandan a la vez mensajes corrientes: ninguno se queda fuera. El tope sigue siendo de
// cada uno, y lo grande sigue contando contra la persona.
func TestFiftyAgentsOfOnePersonDoNotBlockEachOther(t *testing.T) {
	person := uuid.New()
	ctxOf := func(agent uuid.UUID) context.Context {
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: agent} })
		return ChargeTo(ctx, person)
	}
	var held []func()
	defer func() {
		for _, done := range held {
			done()
		}
	}()
	take := func(ctx context.Context, n int64) error {
		account, _, _ := Who(ctx)
		s, err := admit(bodyKey(ctx, n), account, false, n)
		if err == nil {
			held = append(held, s.done)
		}
		return err
	}
	for i := range 50 {
		if err := take(ctxOf(uuid.New()), 4<<10); err != nil {
			t.Fatalf("agente %d: %v", i, err)
		}
	}
	one := ctxOf(uuid.New())
	for range smallPerAccount {
		if err := take(one, 4<<10); err != nil {
			t.Fatal(err)
		}
	}
	if take(one, 4<<10) == nil {
		t.Fatal("un solo agente no pasa de su tope")
	}
	if take(ctxOf(uuid.New()), 1<<20) != nil || take(ctxOf(uuid.New()), 1<<20) != nil || take(ctxOf(uuid.New()), 1<<20) == nil {
		t.Fatal("lo grande cuenta contra la persona")
	}
}

// Una cuenta con cincuenta agentes a tope, por trozos y con respuestas largas (no se cierra nada), no deja fuera a otra, que
// entra a la primera. Lo que pasó a disco queda libre en cuanto se lee, aunque la respuesta siga; lo de memoria, al cerrarlo.
func TestOneAccountCannotTakeItAll(t *testing.T) {
	if err := SetSpool(t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	defer func() { bodies.dir = "" }()
	ctxOf := func(person, agent uuid.UUID) context.Context {
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: agent} })
		return ChargeTo(ctx, person)
	}
	var held []*Received
	defer func() {
		for _, b := range held {
			_ = b.Close()
		}
	}()
	person, big := uuid.New(), bytes.Repeat([]byte("a"), 300<<10)
	receive := func(ctx context.Context, length int64, data []byte) (*Received, error) {
		b, err := Receive(ctx, httptest.NewRecorder(), length, bytes.NewReader(data))
		if err == nil {
			held = append(held, b)
		}
		return b, err
	}
	for range 50 {
		agent := ctxOf(person, uuid.New())
		for range 4 {
			_, _ = receive(agent, -1, big)
		}
		for range smallPerAccount {
			_, _ = receive(agent, smallBody, big[:smallBody])
		}
	}
	if bodies.memoryBy[person] > memoryPerAccount || bodies.diskBy[person] > diskPerAccount {
		t.Fatalf("la cuenta pasa de su parte: memoria %d, disco %d", bodies.memoryBy[person], bodies.diskBy[person])
	}
	other := uuid.New()
	for _, length := range []int64{-1, int64(len(big)), 4 << 10} {
		data := big
		if length == 4<<10 {
			data = big[:length]
		}
		b, err := receive(ctxOf(other, uuid.New()), length, data)
		if err != nil {
			t.Fatalf("otra cuenta, %d: %v", length, err)
		}
		if _, err := io.ReadAll(b); err != nil {
			t.Fatal(err)
		}
	}
	if bodies.diskBy[other] != 0 || bodies.memoryBy[other] != smallFloor {
		t.Fatalf("leído: el disco queda libre y lo de memoria cuenta hasta cerrar: %d, %d", bodies.diskBy[other], bodies.memoryBy[other])
	}
	_ = held[len(held)-1].Close()
	if bodies.memoryBy[other] != 0 {
		t.Fatalf("cerrado, no queda nada: %d", bodies.memoryBy[other])
	}
}

// Los visitantes sin cuenta comparten una octava parte, vengan de las direcciones que vengan.
func TestAnonymousShareOneEighth(t *testing.T) {
	var held []func()
	defer func() {
		for _, done := range held {
			done()
		}
	}()
	big, small := 0, 0
	for range 100 {
		who := uuid.New()
		if s, err := admit(who, who, true, 1<<20); err == nil {
			big++
			held = append(held, s.done)
		}
	}
	for range 1000 {
		who := uuid.New()
		if s, err := admit(who, who, true, smallBody); err == nil {
			small++
			held = append(held, s.done)
		}
	}
	if big != bigAnonymous || bodies.anonMemory > memoryAnonymous || small == 0 {
		t.Fatalf("sin cuenta: %d grandes, %d pequeños, %d de memoria", big, small, bodies.anonMemory)
	}
}

type spyReader struct{ read bool }

func (s *spyReader) Read([]byte) (int, error) { s.read = true; return 0, io.EOF }

// Varias cuentas que llenan lo suyo no dejan fuera a la que llega: la última cuarta parte es para quien no tiene nada dentro.
func TestSeveralAccountsCannotShutOutANewOne(t *testing.T) {
	var held []func()
	defer func() {
		for _, done := range held {
			done()
		}
	}()
	take := func(who uuid.UUID, n int64) bool {
		s, err := admit(who, who, false, n)
		if err == nil {
			held = append(held, s.done)
		}
		return err == nil
	}
	for range 8 {
		who := uuid.New()
		for range 40 {
			take(who, bodyInMemory)
		}
		take(who, 1<<20)
		take(who, 1<<20)
	}
	newcomer := uuid.New()
	if !take(newcomer, bodyInMemory) || !take(uuid.New(), 1<<20) {
		t.Fatalf("la que llega no entra: memoria %d, grandes %d", bodies.memory, bodies.big)
	}
}
