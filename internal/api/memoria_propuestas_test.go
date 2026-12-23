package api_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/tope"
)

// bodyRead anota si alguien llegó a leer el cuerpo.
type bodyRead struct{ read bool }

func (b *bodyRead) Read([]byte) (int, error) { b.read = true; return 0, io.EOF }

// Sin memoria, una propuesta se rechaza con su cuerpo ya recibido (hasta 12 MiB por petición), sin leerlo como JSON.
func TestPropuestaPorAPISinMemoria(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	for range 3 {
		who := uuid.New()
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: who} })
		_, release, err := tope.Heavy.Reserve(ctx, tope.Heavy.Total()/4)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	body := &bodyRead{}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/acme/abierto/proposals", body)
	req.ContentLength = 12 << 20
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("código %d: %s", w.Code, w.Body)
	}
}

// leyendo avisa cuando el servidor, ya con parte del cuerpo, se pone a esperar lo que falta.
type leyendo struct {
	io.ReadCloser
	n       int
	waiting func()
}

func (l *leyendo) Read(p []byte) (int, error) {
	if l.n > 0 {
		l.waiting()
	}
	n, err := l.ReadCloser.Read(p)
	l.n += n
	return n, err
}

// Ataque: el cuerpo de una propuesta por la API, sin decir que es JSON o sin llegar a mandarlo. Lo primero no se lee; lo
// segundo no retiene memoria y el plazo corta la espera.
func TestPropuestaPorAPIQueGoteaNoRetieneMemoria(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	const path = "/api/v1/projects/acme/abierto/proposals"

	for _, types := range [][]string{nil, {"application/jsonX"}, {"application/json", "application/json"}, {"multipart/form-data; boundary=a"}} {
		body := &bodyRead{}
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.ContentLength = 12 << 20
		req.RemoteAddr = "198.51.100.3:5555"
		for _, ct := range types {
			req.Header.Add("Content-Type", ct)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusUnsupportedMediaType || body.read {
			t.Errorf("%q: código %d, cuerpo leído %v: %s", types, w.Code, body.read, w.Body)
		}
	}

	waiting := make(chan struct{})
	signal := sync.OnceFunc(func() { close(waiting) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(tope.WithBodyGraceForTest(r.Context(), time.Second))
		r.Body = &leyendo{ReadCloser: r.Body, waiting: signal}
		f.h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	before := tope.Heavy.Used()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = io.WriteString(conn, "POST "+path+" HTTP/1.1\r\nHost: localhost:8080\r\nContent-Type: application/json\r\n"+
		"Authorization: Bearer "+tok+"\r\nContent-Length: 3000000\r\n\r\n{")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-waiting:
	case <-time.After(time.Minute):
		t.Fatal("el servidor no llegó a esperar el cuerpo")
	}
	if now := tope.Heavy.Used(); now != before {
		t.Fatalf("memoria apartada mientras llega el cuerpo: %d (antes %d)", now, before)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Minute))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("la conexión siguió esperando el cuerpo: %v", err)
	}
	defer res.Body.Close()
	if now := tope.Heavy.Used(); res.StatusCode != http.StatusRequestTimeout || now != before {
		t.Fatalf("código %d, memoria apartada %d (antes %d)", res.StatusCode, now, before)
	}
}
