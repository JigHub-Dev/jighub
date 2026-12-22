package jigd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
)

// fakeJigd responde cada petición con lo que devuelve handler y cierra.
func fakeJigd(t *testing.T, handler func(op string, args map[string]any) (any, *Error)) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "jh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req request
				_ = json.Unmarshal(line, &req)
				res, e := handler(req.Op, req.Args)
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"] = false
					resp["error"] = map[string]any{"code": e.Code, "message": e.Message, "details": e.Details}
				} else {
					resp["ok"] = true
					resp["result"] = res
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return New(sock)
}

func TestLogDecodesRecords(t *testing.T) {
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op != "log" || args["project"] != "jig" {
			t.Errorf("op inesperada %s %v", op, args)
		}
		return map[string]any{"tip": 80, "records": []map[string]any{{
			"tx": 80, "parent": 79, "agent": "ana", "kind": map[string]any{"type": "revert", "of": 30},
			"files": 1, "links": 2, "motive": "m", "time_unix_ms": 1797865682778,
		}}}, nil
	})
	got, err := c.Log(context.Background(), "jig", 0, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	r := got.Records[0]
	if got.Tip != 80 || r.Tx != 80 || r.Kind.Type != "revert" || *r.Kind.Of != 30 || r.Links != 2 {
		t.Fatalf("registro mal leído: %+v", got)
	}
}

func TestShowDecodesLinksObject(t *testing.T) {
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		return map[string]any{
			"tx": 80, "agent": "ana", "kind": map[string]any{"type": "land"}, "motive": "m",
			"agent_says": map[string]any{"motive": "m", "notes": map[string]any{"text": "hola", "bytes": 4}},
			"server_saw": map[string]any{"batch_size": 3, "check": map[string]any{"command": "cargo check", "duration_ms": 693}},
			"links":      map[string]any{"in": []any{}, "out": []map[string]any{{"kind": "follows", "tx": 77}}},
			"changes":    []map[string]any{{"op": "modify", "path": "a.md", "size": 10}},
		}, nil
	})
	got, err := c.Show(context.Background(), "jig", 80)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentSays.Notes.Text != "hola" || got.ServerSaw.BatchSize != 3 || len(got.LinkSet.Out) != 1 || got.LinkSet.Out[0].Tx != 77 {
		t.Fatalf("ficha mal leída: %+v", got)
	}
}

// Lo que jighub no registró no sale del cliente. `start` abre una carpeta de trabajo y jighub escribe sin ellas (`land` con `files`).
func TestErrorsAndReadOnly(t *testing.T) {
	var sent []string
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		sent = append(sent, op)
		return nil, &Error{Code: "NotFound", Message: "no existe"}
	})
	_, err := c.Show(context.Background(), "jig", 999)
	if !IsNotFound(err) {
		t.Fatalf("esperaba NotFound, obtuve %v", err)
	}
	if err := c.Call(context.Background(), "start", nil, nil); err == nil || !slices.Equal(sent, []string{"show"}) {
		t.Fatalf("el cliente no debe enviar start: %v, llegaron %v", err, sent)
	}
}

func TestUnavailable(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "no-existe.sock"))
	_, err := c.Projects(context.Background())
	if err == nil || !errorsIs(err, ErrUnavailable) {
		t.Fatalf("esperaba ErrUnavailable, obtuve %v", err)
	}
}

func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Un jigd al que le falta una operación da un solo mensaje de versión, igual para todas las pantallas.
func TestOldJigdSaysItsVersion(t *testing.T) {
	c := fakeJigd(t, func(op string, _ map[string]any) (any, *Error) {
		return nil, &Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	})
	_, err := c.Trunks(context.Background(), "jig")
	var je *Error
	if !errors.As(err, &je) || je.Code != CodeOutdated || je.Op != "trunks" || err.Error() != "jigd es demasiado viejo para esta versión de jighub: no conoce la operación «trunks». Actualiza jigd a una versión de jig que entre y una cambios sin carpeta de trabajo." {
		t.Fatalf("jigd viejo: %v", err)
	}
}

// Un `git_push` entra las confirmaciones de una en una: su `Busy` puede llegar con parte dentro y no se repite a ciegas.
func TestBusyDeGitPushNoSeRepite(t *testing.T) {
	var n atomic.Int64
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		n.Add(1)
		return nil, &Error{Code: "Busy", Message: "la confirmación abc123 no entró: el lote cambió mientras tanto"}
	})
	_, err := c.GitPush(context.Background(), "jig", "/srv/espejo.git", "b", "a")
	if _, busy := Limited(err); !busy || n.Load() != 1 {
		t.Fatalf("intentos=%d err=%v", n.Load(), err)
	}
}
