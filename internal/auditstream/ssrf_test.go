package auditstream

// Un destino no puede apuntar a direcciones internas del servidor: ni escritas tal cual, ni por un nombre que resuelve
// adentro (o que pasa a hacerlo después de validado), ni por una redirección. Sin base de datos y sin salir de la máquina:
// el DNS es uno propio en 127.0.0.1.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/net/dns/dnsmessage"

	"jighub/internal/netguard"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

type fakeDNS struct {
	mu    sync.Mutex
	ip    netip.Addr
	asked []string
}

func (d *fakeDNS) points(ip string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ip = netip.MustParseAddr(ip)
}

func (d *fakeDNS) wasAsked(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.asked, name+".")
}

// newFakeDNS hace que todo nombre resuelva a la IP que diga points, mientras dura la prueba.
func newFakeDNS(t *testing.T) *fakeDNS {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDNS{ip: netip.MustParseAddr("127.0.0.1")}
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			d.mu.Lock()
			ip := d.ip
			d.asked = append(d.asked, q.Name.String())
			d.mu.Unlock()
			msg := dnsmessage.Message{Header: dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true, RecursionAvailable: true}, Questions: []dnsmessage.Question{q}}
			rh := dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: dnsmessage.ClassINET}
			switch {
			case q.Type == dnsmessage.TypeA && ip.Is4():
				msg.Answers = []dnsmessage.Resource{{Header: rh, Body: &dnsmessage.AResource{A: ip.As4()}}}
			case q.Type == dnsmessage.TypeAAAA && ip.Is6():
				msg.Answers = []dnsmessage.Resource{{Header: rh, Body: &dnsmessage.AAAAResource{AAAA: ip.As16()}}}
			}
			if out, err := msg.Pack(); err == nil {
				_, _ = pc.WriteTo(out, from)
			}
		}
	}()
	prev := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
	}}
	t.Cleanup(func() {
		net.DefaultResolver = prev
		_ = pc.Close()
	})
	return d
}

// trap es un servicio interno: cuenta las conexiones que le llegan y las cierra.
func trap(t *testing.T) (port string, connections func() int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var n atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = c.Close()
		}
	}()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port), n.Load
}

func guarded(t *testing.T, allowPrivate bool) *Service {
	t.Helper()
	return New(nil, nil, Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: allowPrivate})
}

func stored(t *testing.T, s *Service, kind, url string) store.AuditStream {
	t.Helper()
	r := store.AuditStream{ID: uuid.New(), Kind: kind, Format: FormatJSONL, Url: url}
	if kind == KindS3 {
		r.Bucket, r.Region, r.AccessKeyID = "auditoria", "us-east-1", "AKIAIOSFODNN7EXAMPLE"
	}
	var err error
	if r.SecretSealed, err = s.seal(r.ID, "secret", "clave-de-prueba"); err != nil {
		t.Fatal(err)
	}
	return r
}

func post(s *Service, r store.AuditStream) delivery {
	return s.deliver(context.Background(), r, outgoing{body: []byte("{}\n"), contentType: "application/x-ndjson", batchID: "1", key: "a/b.jsonl"})
}

func TestNoSeAceptaUnaDireccionInterna(t *testing.T) {
	s := guarded(t, false)
	for _, url := range []string{
		"https://127.0.0.1", "https://127.0.0.1:5432", "https://10.0.0.1", "https://172.16.0.1", "https://192.168.1.1",
		"https://169.254.169.254", "https://100.64.0.1", "https://0.0.0.0", "https://[::1]", "https://[fd00::1]", "https://[fe80::1]",
		"https://[::ffff:127.0.0.1]", "https://[64:ff9b::7f00:1]", "https://[2002:7f00:1::]",
		"https://localhost", "https://jigd.localhost", "https://db.internal", "https://nas.local", "http://siem.example.com",
	} {
		https := Input{Kind: KindHTTPS, Format: FormatJSONL, Name: "n", URL: url}
		s3 := Input{Kind: KindS3, Name: "n", URL: url, Bucket: "auditoria", AccessKeyID: "AKIAIOSFODNN7EXAMPLE"}
		for _, in := range []Input{https, s3} {
			if _, err := s.clean(in); err == nil {
				t.Errorf("%s %s: se aceptó al guardar", in.Kind, url)
			}
			// Y aunque estuviera guardada (la instalación cambió), no se envía.
			if d := post(s, stored(t, s, in.Kind, url)); !d.fatal || d.err == "" {
				t.Errorf("%s %s: %+v", in.Kind, url, d)
			}
		}
	}
}

// El nombre pasa la validación (no se resuelve al guardar) y al conectar apunta adentro: se mira la IP a la que de verdad se
// va a conectar, así que no llega ni a abrirse la conexión.
func TestUnNombreQuePasaAApuntarAdentroNoConecta(t *testing.T) {
	dns := newFakeDNS(t)
	port, connections := trap(t)
	strict, internal := guarded(t, false), guarded(t, true)
	blocked := webhooks.PublicError(netguard.ErrBlocked)

	targets := map[string]store.AuditStream{
		"siem.example.com":           stored(t, strict, KindHTTPS, "https://siem.example.com:"+port+"/logs"),
		"s3.example.com":             stored(t, strict, KindS3, "https://s3.example.com:"+port),
		"auditoria.s3.amazonaws.com": stored(t, strict, KindS3, "https://s3.amazonaws.com"),
	}
	for _, url := range []string{"https://siem.example.com:" + port + "/logs", "https://s3.example.com:" + port} {
		if _, err := strict.clean(Input{Kind: KindHTTPS, Format: FormatJSONL, Name: "n", URL: url}); err != nil {
			t.Fatalf("el nombre en sí es válido: %v", err)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.10", "169.254.169.254", "::1", "fd00::5"} {
		dns.points(ip)
		for name, r := range targets {
			if d := post(strict, r); d.err != blocked || d.status != 0 {
				t.Errorf("%s -> %s: %+v", name, ip, d)
			}
			if !dns.wasAsked(name) {
				t.Fatalf("%s no pasó por el DNS de la prueba", name)
			}
		}
	}
	if n := connections(); n != 0 {
		t.Fatalf("llegaron %d conexiones al servicio interno", n)
	}

	// Control: el DNS de la prueba sí lleva hasta el servicio interno cuando la instalación permite la red privada.
	dns.points("127.0.0.1")
	for _, name := range []string{"siem.example.com", "s3.example.com"} {
		before := connections()
		if d := post(internal, targets[name]); d.err == "" || connections() == before {
			t.Errorf("control %s: %+v, %d conexiones", name, d, connections())
		}
	}
	// El enlace local sigue cerrado aun así.
	dns.points("169.254.169.254")
	if d := post(internal, targets["siem.example.com"]); d.err != blocked {
		t.Errorf("enlace local con red privada permitida: %+v", d)
	}
	if strict.client.Transport.(*http.Transport).Proxy != nil {
		t.Error("sin red privada no se sale por un proxy del entorno: saltaría la comprobación de la IP")
	}
}

// Ninguna redirección se sigue, ni con la red privada permitida: el segundo servicio no recibe nada.
func TestNoSeSiguenRedirecciones(t *testing.T) {
	var reached atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer inner.Close()

	var code atomic.Int32
	var to atomic.Value
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", to.Load().(string))
		w.WriteHeader(int(code.Load()))
	}))
	defer first.Close()

	s := guarded(t, true)
	for _, location := range []string{inner.URL + "/latest/meta-data", "http://169.254.169.254/latest/meta-data", "/dentro"} {
		to.Store(location)
		for _, status := range []int{301, 302, 303, 307, 308} {
			code.Store(int32(status))
			for _, kind := range []string{KindHTTPS, KindS3} {
				d := post(s, stored(t, s, kind, first.URL))
				if d.status != status || !strings.Contains(d.err, "no se siguen redirecciones") {
					t.Errorf("%s %d a %s: %+v", kind, status, location, d)
				}
			}
		}
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("la redirección se siguió %d veces", n)
	}

	req := httptest.NewRequest(http.MethodPost, "https://127.0.0.1/", nil)
	if err := guarded(t, false).client.CheckRedirect(req, []*http.Request{req}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("sin red privada: %v", err)
	}
}
