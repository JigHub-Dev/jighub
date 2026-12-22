package auditstream

// Contra un almacén S3 de verdad y local (MinIO, RustFS). Se salta si no se le dice dónde está:
//
//	JIGHUB_E2E_S3=http://127.0.0.1:9000 JIGHUB_E2E_S3_KEY=… JIGHUB_E2E_S3_SECRET=… go test ./internal/auditstream -run S3Real

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

type realS3 struct {
	t      *testing.T
	target s3Target
}

// do firma y manda una petición, y devuelve el estado, el código de error de S3 y el cuerpo.
func (r realS3) do(req *http.Request) (int, string, []byte, error) {
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, s3ErrorCode(body), body, err
}

func (r realS3) put(t s3Target, key string, body []byte, now time.Time) (int, string, error) {
	req, err := s3Request(context.Background(), t, key, body, "application/x-ndjson", now)
	if err != nil {
		r.t.Fatal(err)
	}
	status, code, _, err := r.do(req)
	return status, code, err
}

func (r realS3) get(key string) (int, []byte) {
	u, err := objectURL(r.target.endpoint, r.target.bucket, key)
	if err != nil {
		r.t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, u.String(), nil)
	signS3(req, hexSHA(nil), r.target.accessKey, r.target.secretKey, r.target.region, time.Now())
	status, _, body, err := r.do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	return status, body
}

// cutting es un intermediario que corta la conexión cuando han pasado n bytes hacia el almacén.
func cutting(t *testing.T, endpoint string, n int64) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", u.Host)
			if err != nil {
				_ = in.Close()
				continue
			}
			go func() { _, _ = io.Copy(in, out) }()
			go func() {
				_, _ = io.CopyN(out, in, n)
				_ = in.Close()
				_ = out.Close()
			}()
		}
	}()
	return "http://" + l.Addr().String()
}

func TestS3Real(t *testing.T) {
	endpoint := os.Getenv("JIGHUB_E2E_S3")
	if endpoint == "" {
		t.Skip("sin JIGHUB_E2E_S3")
	}
	s := realS3{t: t, target: s3Target{endpoint: endpoint, region: "us-east-1", bucket: "jighub-prueba-" + strconv.FormatInt(time.Now().Unix(), 36),
		accessKey: os.Getenv("JIGHUB_E2E_S3_KEY"), secretKey: os.Getenv("JIGHUB_E2E_S3_SECRET")}}
	req, _ := http.NewRequest(http.MethodPut, endpoint+"/"+s.target.bucket, nil)
	signS3(req, hexSHA(nil), s.target.accessKey, s.target.secretKey, s.target.region, time.Now())
	if status, code, _, err := s.do(req); err != nil || status != 200 {
		t.Fatalf("no se creó el cubo: %d %s %v", status, code, err)
	}

	body := bytes.Repeat([]byte("{\"uid\":\"aud_1\",\"action\":\"prueba\"}\n"), 60_000) // unos 2 MB
	key := "audit/2026/12/22/1-2-3.jsonl"

	// Corte a media subida: no queda medio objeto, y el reintento con la misma clave lo deja entero.
	cut := s.target
	cut.endpoint = cutting(t, endpoint, int64(len(body)/2))
	status, code, err := s.put(cut, key, body, time.Now())
	t.Logf("corte: estado %d %s, error %v", status, code, err)
	if err == nil && status < 300 {
		t.Fatal("el corte no se notó")
	}
	time.Sleep(2 * time.Second)
	if status, _ := s.get(key); status != http.StatusNotFound {
		t.Fatalf("tras el corte el objeto responde %d", status)
	}
	for range 2 { // y repetirlo lo reescribe, no lo duplica
		if status, code, err := s.put(s.target, key, body, time.Now()); err != nil || status != 200 {
			t.Fatalf("reintento: %d %s %v", status, code, err)
		}
	}
	if status, got := s.get(key); status != 200 || !bytes.Equal(got, body) {
		t.Fatalf("el objeto no es el enviado: %d, %d bytes", status, len(got))
	}

	// Clave que ya no existe y clave secreta cambiada.
	gone, changed := s.target, s.target
	gone.accessKey, changed.secretKey = "clave-revocada", "otra-clave-secreta"
	for _, c := range []struct {
		name, want string
		t          s3Target
		now        time.Time
	}{
		{"clave revocada", "InvalidAccessKeyId", gone, time.Now()},
		{"secreta cambiada", "SignatureDoesNotMatch", changed, time.Now()},
		{"reloj adelantado", "RequestTimeTooSkewed", s.target, time.Now().Add(20 * time.Minute)},
		{"reloj atrasado", "RequestTimeTooSkewed", s.target, time.Now().Add(-20 * time.Minute)},
	} {
		status, code, err := s.put(c.t, "audit/"+c.name+".jsonl", []byte("{}\n"), c.now)
		t.Logf("%s: %d %s %v", c.name, status, code, err)
		if status != http.StatusForbidden || code != c.want {
			t.Errorf("%s: %d %q, se esperaba 403 %s", c.name, status, code, c.want)
		}
	}
}
