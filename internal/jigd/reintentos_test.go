package jigd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// escucha levanta un jigd de mentira en sock. Con cortar, lee la petición y cierra sin contestar.
func escucha(t *testing.T, sock string, cortar bool, vistas *atomic.Int64) net.Listener {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			vistas.Add(1)
			var req struct{ ID string }
			_ = json.Unmarshal(line, &req)
			if !cortar {
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
				_, _ = c.Write(append(b, '\n'))
			}
			c.Close()
		}
	}()
	return ln
}

func socketDePrueba(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "jr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

// Un reinicio de jigd no se nota: la llamada espera a que vuelva, también una escritura porque nunca llegó a salir.
func TestEsperaAQueVuelva(t *testing.T) {
	for _, op := range []string{"log", "approve"} {
		sock := socketDePrueba(t)
		c := New(sock)
		c.WaitFor(5 * time.Second)
		var vistas atomic.Int64
		go func() {
			time.Sleep(300 * time.Millisecond)
			escucha(t, sock, false, &vistas)
		}()
		if err := c.Call(context.Background(), op, nil, nil); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if vistas.Load() != 1 {
			t.Fatalf("%s: enviada %d veces", op, vistas.Load())
		}
	}
}

// Cortada a medias, una lectura se repite y una escritura no: no se sabe si se aplicó.
func TestNoRepiteEscriturasCortadas(t *testing.T) {
	sock := socketDePrueba(t)
	var vistas atomic.Int64
	escucha(t, sock, true, &vistas)
	c := New(sock)
	c.WaitFor(400 * time.Millisecond)
	if err := c.Call(context.Background(), "approve", nil, nil); !errors.Is(err, ErrUnavailable) || vistas.Load() != 1 {
		t.Fatalf("escritura: %v, %d envíos", err, vistas.Load())
	}
	c.downSince.Store(0)
	vistas.Store(0)
	if err := c.Call(context.Background(), "log", nil, nil); !errors.Is(err, ErrUnavailable) || vistas.Load() < 2 {
		t.Fatalf("lectura: %v, %d envíos", err, vistas.Load())
	}
}

// La sonda no espera, y con jigd caído del todo las llamadas dejan de esperar.
func TestCaidoDelTodo(t *testing.T) {
	c := New(socketDePrueba(t))
	c.WaitFor(500 * time.Millisecond)
	tarda := func(op string) time.Duration {
		ini := time.Now()
		if err := c.Call(context.Background(), op, nil, nil); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v", op, err)
		}
		return time.Since(ini)
	}
	if d := tarda("ping"); d > 200*time.Millisecond {
		t.Errorf("la sonda esperó %s", d)
	}
	c.downSince.Store(0)
	if d := tarda("log"); d < 200*time.Millisecond {
		t.Errorf("la lectura no esperó: %s", d)
	}
	time.Sleep(c.wait)
	if d := tarda("log"); d > 100*time.Millisecond {
		t.Errorf("caído del todo se sigue esperando: %s", d)
	}
}

// Una escritura que jigd reconoce por su `id` se repite con el mismo.
func TestRepiteConElMismoID(t *testing.T) {
	sock := socketDePrueba(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ids := make(chan string, 4)
	go func() {
		for i := 0; ; i++ {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var req struct{ ID string }
			_ = json.Unmarshal(line, &req)
			ids <- req.ID
			if i > 0 { // la primera se corta sin contestar
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
				_, _ = c.Write(append(b, '\n'))
			}
			c.Close()
		}
	}()
	c := New(sock)
	c.WaitFor(5 * time.Second)
	if err := c.Call(context.Background(), "project_access", nil, nil); err != nil {
		t.Fatal(err)
	}
	if a, b := <-ids, <-ids; a == "" || a != b {
		t.Fatalf("ids distintos: %q y %q", a, b)
	}
}

// Subir contenido no entra nada en el tronco: cortado a medias se repite y no se cuenta como quizá hecho. El `land`, sí.
func TestCortarUnaSubidaNoDejaDudas(t *testing.T) {
	for _, op := range []string{"blob_missing", "blob_put", "land"} {
		sock := socketDePrueba(t)
		var vistas atomic.Int64
		escucha(t, sock, true, &vistas)
		c := New(sock)
		c.WaitFor(400 * time.Millisecond)
		err := c.Call(context.Background(), op, nil, nil)
		if !errors.Is(err, ErrUnavailable) || MaybeDone(err) != (op == "land") || vistas.Load() < 2 {
			t.Errorf("%s: %v (quizá hecho: %v), %d envíos", op, err, MaybeDone(err), vistas.Load())
		}
	}
}

// «No hubo conexión» y «me estoy parando» aseguran que jig no hizo nada; una escritura cortada o el 503 de un proxy, no.
func TestNeverSent(t *testing.T) {
	dial := sinRespuesta(&net.OpError{Op: "dial", Err: errors.New("no hay nadie")})
	cut := sinRespuesta(&net.OpError{Op: "read", Err: errors.New("cortado")})
	stopping := &Error{Code: "Unavailable", Details: []byte(`{"reason":"shutting_down"}`)}
	proxy := &Error{Code: "Unavailable", NotJig: true}
	if err := quiza("approve", stopping); !NeverSent(err) || !repetible("approve", err) {
		t.Error("parándose")
	}
	if err := quiza("approve", proxy); NeverSent(err) || !MaybeDone(err) || repetible("approve", err) {
		t.Error("proxy")
	}
	if !NeverSent(quiza("land", dial)) || NeverSent(quiza("land", cut)) || NeverSent(quizaHecha{dial}) || NeverSent(errors.New("otra cosa")) {
		t.Error("NeverSent")
	}
}
