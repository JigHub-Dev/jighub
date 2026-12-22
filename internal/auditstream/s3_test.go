package auditstream

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Los dos ejemplos publicados por AWS para SigV4 con la firma en la cabecera (claves de ejemplo de su documentación).
func TestFirmaS3ConLosEjemplosDeAWS(t *testing.T) {
	const access, key = "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

	firma := func(req *http.Request, body []byte) string {
		signS3(req, hexSHA(body), access, key, "us-east-1", at)
		_, sig, _ := strings.Cut(req.Header.Get("Authorization"), "Signature=")
		return sig
	}

	u, err := objectURL("https://s3.amazonaws.com", "examplebucket", "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	get, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	get.Header.Set("Range", "bytes=0-9")
	if got := firma(get, nil); got != "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41" {
		t.Errorf("GET: %s", got)
	}

	u, err = objectURL("https://s3.amazonaws.com", "examplebucket", "test$file.text")
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "examplebucket.s3.amazonaws.com" || u.EscapedPath() != "/test%24file.text" {
		t.Fatalf("dirección: %s %s", u.Host, u.EscapedPath())
	}
	put, err := http.NewRequest(http.MethodPut, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	put.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
	put.Header.Set("X-Amz-Storage-Class", "REDUCED_REDUNDANCY")
	if got := firma(put, []byte("Welcome to Amazon S3.")); got != "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd" {
		t.Errorf("PUT: %s", got)
	}
}

func TestDireccionDeUnObjetoEnOtroAlmacen(t *testing.T) {
	u, err := objectURL("https://minio.example.com:9000", "auditoria", "a b/c+d.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if got := u.String(); got != "https://minio.example.com:9000/auditoria/a%20b/c%2Bd.jsonl" {
		t.Errorf("con el cubo en la ruta: %s", got)
	}
	if code := s3ErrorCode([]byte(`<Error><Code>AccessDenied</Code><Message>x</Message></Error>`)); code != "AccessDenied" {
		t.Errorf("código: %q", code)
	}
}
