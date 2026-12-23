package api

import (
	"crypto/sha256"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

// IdempotencySkipped son las rutas que no usan la memoria común, para comprobar desde fuera que existen.
func IdempotencySkipped() []string {
	out := []string{}
	for p := range idemSkip {
		out = append(out, p)
	}
	return out
}

func TestIdempotencyStore(t *testing.T) {
	var s idemStore
	var zero [sha256.Size]byte
	now := time.Now()
	ana, beto := uuid.New(), uuid.New()

	if _, found, room := s.begin("a", ana, zero, now); found || !room {
		t.Fatal("la primera abre")
	}
	if e, found, _ := s.begin("a", ana, zero, now.Add(time.Hour)); !found || e.done {
		t.Fatal("en curso no caduca")
	}
	s.abort("a")
	if _, found, _ := s.begin("a", ana, zero, now); found {
		t.Fatal("lo abandonado se puede repetir")
	}
	s.finish("a", 201, nil, []byte("x"), zero, now)
	s.abort("a") // no toca lo que terminó
	if e, found, _ := s.begin("a", ana, zero, now.Add(time.Minute)); !found || !e.done || string(e.resp) != "x" {
		t.Fatalf("lo guardado: %v %+v", found, e)
	}
	if _, found, _ := s.begin("a", ana, zero, now.Add(idemTTL)); found {
		t.Fatal("caduca")
	}
	s.abort("a")

	s.begin("de-beto", beto, zero, now)
	s.finish("de-beto", 201, nil, nil, zero, now)
	// Ana llena su cupo: se tira lo suyo más viejo, nunca lo de Beto.
	for i := range idemOwnEntries + 5 {
		id := "ana-" + strconv.Itoa(i)
		if _, _, room := s.begin(id, ana, zero, now); !room {
			t.Fatalf("sin sitio en %d", i)
		}
		s.finish(id, 201, nil, nil, zero, now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(s.m) != idemOwnEntries+1 || s.m["de-beto"] == nil || s.m["ana-0"] != nil {
		t.Fatalf("cupo por cuenta: %d", len(s.m))
	}
	// Los bytes también son por cuenta, y una respuesta grande no se guarda.
	big := make([]byte, idemMaxResponse)
	for i := range 2 * idemOwnBytes / idemMaxResponse {
		id := "gorda-" + strconv.Itoa(i)
		s.begin(id, ana, zero, now)
		s.finish(id, 201, nil, big, zero, now.Add(time.Second))
	}
	total := 0
	for _, e := range s.m {
		if e.account == ana {
			total += e.size()
		}
	}
	if total > idemOwnBytes || s.m["de-beto"] == nil {
		t.Fatalf("bytes por cuenta: %d", total)
	}
	s.begin("enorme", ana, zero, now)
	s.finish("enorme", 201, nil, make([]byte, idemMaxResponse+1), zero, now)
	if e := s.m["enorme"]; e == nil || !e.dropped || e.resp != nil {
		t.Fatalf("respuesta grande: %+v", e)
	}
	// Con todo en curso no se abre otra.
	var busy idemStore
	for i := range idemOwnEntries {
		busy.begin(strconv.Itoa(i), ana, zero, now)
	}
	if _, _, room := busy.begin("otra", ana, zero, now); room {
		t.Fatal("cupo en curso")
	}
	if _, _, room := busy.begin("otra", beto, zero, now); !room {
		t.Fatal("el cupo de una cuenta no frena a otra")
	}
}
