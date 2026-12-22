package auditstream_test

// Receptores locales que contestan como dicen las guías de Splunk (HEC) y de Datadog (POST /api/v2/logs). Con los servicios
// de verdad no se ha probado.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/auditstream"
)

type collector struct {
	mu     sync.Mutex
	status int    // lo que contesta a partir de ahora
	body   string // con su cuerpo
	limit  int    // por encima de estos bytes, 413
	got    []hit
	taken  [][]byte // los cuerpos aceptados
	srv    *httptest.Server
}

func newCollector(t *testing.T, status int, body string) *collector {
	c := &collector{status: status, body: body}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.got = append(c.got, hit{method: req.Method, path: req.URL.Path, h: req.Header.Clone(), body: b})
		if c.limit > 0 && len(b) > c.limit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if c.status < 300 {
			c.taken = append(c.taken, b)
		}
		w.WriteHeader(c.status)
		_, _ = io.WriteString(w, c.body)
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *collector) answer(status int, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status, c.body = status, body
}

func (c *collector) requests() []hit { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.got) }

func (c *collector) accepted() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.taken)
}

func (e *env) httpsURL(t *testing.T, sc auditstream.Scope, url string) (auditstream.Stream, string) {
	t.Helper()
	st, signing, err := e.s.Create(e.ctx, sc, e.ana, "", auditstream.Input{Kind: auditstream.KindHTTPS, Format: auditstream.FormatJSONL, Name: "siem", URL: url})
	if err != nil {
		t.Fatal(err)
	}
	return st, signing
}

type refusal struct {
	status int
	body   string
}

// Cada rechazo deja todo pendiente, sin pausar, y el reintento lleva el mismo lote hasta que el receptor lo acepta.
func TestLosReceptoresSegunSuGuia(t *testing.T) {
	cases := []struct {
		format, path, header, value string
		ok                          refusal
		errs                        []refusal
	}{
		{auditstream.FormatSplunk, "/services/collector/event", "Authorization", "Splunk tok-de-prueba",
			refusal{200, `{"text":"Success","code":0}`},
			[]refusal{{401, `{"text":"Invalid authorization","code":3}`}, {403, `{"text":"Invalid token","code":4}`},
				{429, ""}, {500, `{"text":"Internal server error","code":8}`}, {503, `{"text":"Server is busy","code":9}`}}},
		{auditstream.FormatDatadog, "/api/v2/logs", "DD-API-KEY", "tok-de-prueba", refusal{202, "{}"},
			[]refusal{{400, ""}, {403, ""}, {408, ""}, {429, ""}, {500, ""}, {503, ""}}},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			e := setup(t, nil)
			sc := auditstream.Scope{Org: e.a.ID}
			c := newCollector(t, tc.errs[0].status, tc.errs[0].body)
			st, _, err := e.s.Create(e.ctx, sc, e.ana, "", auditstream.Input{Kind: auditstream.KindHTTPS, Format: tc.format, Name: "siem",
				URL: c.srv.URL + tc.path, Token: "tok-de-prueba"})
			if err != nil {
				t.Fatal(err)
			}
			e.write(t, &e.a, "prueba.uno")
			pending := e.get(t, sc, st.ID).Pending
			for _, r := range tc.errs {
				c.answer(r.status, r.body)
				e.send(t, st.ID, &e.a)
				got := e.get(t, sc, st.ID)
				if got.Pending != pending || got.PausedAt != nil || got.NextAttemptAt == nil || !strings.Contains(got.LastError, "respondió ") {
					t.Fatalf("tras un %d: %+v", r.status, got)
				}
				e.now = got.NextAttemptAt.Add(time.Second)
			}
			c.answer(tc.ok.status, tc.ok.body)
			e.send(t, st.ID, &e.a)
			if got := e.get(t, sc, st.ID); got.Pending != 0 || got.Sent != pending {
				t.Fatalf("tras aceptar: %+v", got)
			}
			reqs := c.requests()
			for i, h := range reqs {
				if h.method != http.MethodPost || h.path != tc.path || h.h.Get(tc.header) != tc.value || h.h.Get("Content-Type") != "application/json" {
					t.Fatalf("petición %d: %s %s %v", i, h.method, h.path, h.h)
				}
				if !bytes.Equal(h.body, reqs[0].body) {
					t.Fatalf("el reintento %d no lleva el mismo lote", i)
				}
			}
			if len(reqs) != len(tc.errs)+1 {
				t.Fatalf("%d peticiones", len(reqs))
			}
			if tc.format == auditstream.FormatDatadog {
				var list []map[string]any
				if err := json.Unmarshal(reqs[0].body, &list); err != nil || len(list) > 1000 || len(reqs[0].body) > 5<<20 {
					t.Fatalf("no es un lote que admita el intake: %d entradas, %v", len(list), err)
				}
				return
			}
			dec := json.NewDecoder(bytes.NewReader(reqs[0].body))
			for dec.More() {
				var ev map[string]any
				if err := dec.Decode(&ev); err != nil || ev["time"] == nil || ev["event"] == nil {
					t.Fatalf("objeto de HEC incompleto: %v %v", ev, err)
				}
			}
		})
	}
}

// Ante un 413 el lote se parte hasta que cabe: llega todo, en orden y sin repetir.
func TestUnLoteDemasiadoGrandeSeParte(t *testing.T) {
	e := setup(t, nil)
	sc := auditstream.Scope{Org: e.a.ID}
	c := newCollector(t, http.StatusOK, "")
	c.limit = 1500
	st, _ := e.httpsURL(t, sc, c.srv.URL)
	for range 12 {
		e.write(t, &e.a, "prueba.grande")
	}
	pending := e.get(t, sc, st.ID).Pending
	e.send(t, st.ID, &e.a)
	got := e.get(t, sc, st.ID)
	if got.Pending != 0 || got.Sent != pending || got.LastError != "" {
		t.Fatalf("%+v", got)
	}
	seen := map[string]bool{}
	for _, body := range c.accepted() {
		for _, line := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
			var rec struct {
				UID string `json:"uid"`
			}
			if err := json.Unmarshal(line, &rec); err != nil || seen[rec.UID] {
				t.Fatalf("línea repetida o rota: %s %v", line, err)
			}
			seen[rec.UID] = true
		}
	}
	if int64(len(seen)) != pending {
		t.Fatalf("llegaron %d de %d", len(seen), pending)
	}

	// Si ni un solo evento cabe, es un fallo del destino: queda pendiente y a la vista.
	c.mu.Lock()
	c.limit = 10
	c.mu.Unlock()
	e.write(t, &e.a, "prueba.enorme")
	e.send(t, st.ID, &e.a)
	if got := e.get(t, sc, st.ID); got.Pending != 1 || !strings.Contains(got.LastError, "413") {
		t.Fatalf("%+v", got)
	}
}

// Con un certificado que no vale no sale nada, ni por HTTPS ni a un cubo.
func TestUnCertificadoMaloNoRecibeNada(t *testing.T) {
	e := setup(t, nil)
	sc := auditstream.Scope{Org: e.a.ID}
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
	}))
	t.Cleanup(srv.Close)
	inputs := []auditstream.Input{
		{Kind: auditstream.KindHTTPS, Format: auditstream.FormatJSONL, Name: "siem", URL: srv.URL},
		{Kind: auditstream.KindS3, Name: "cubo", URL: srv.URL, Bucket: "auditoria", AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretKey: "clave-de-prueba"},
	}
	for _, in := range inputs {
		st, _, err := e.s.Create(e.ctx, sc, e.ana, "", in)
		if err != nil {
			t.Fatal(err)
		}
		pending := e.get(t, sc, st.ID).Pending
		e.send(t, st.ID, &e.a)
		if got := e.get(t, sc, st.ID); got.Pending != pending || got.PausedAt != nil || !strings.Contains(got.LastError, "certificado") {
			t.Fatalf("%s: %+v", in.Kind, got)
		}
		if _, err := e.s.Test(e.ctx, sc, st.ID, e.ana, "acme", ""); err == nil || !strings.Contains(err.Error(), "certificado") {
			t.Fatalf("%s, prueba: %v", in.Kind, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("%d peticiones llegaron a un servidor con certificado malo", calls)
	}
}
