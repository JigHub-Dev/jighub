package auditstream

// Subida de un objeto a un almacén S3 (AWS, R2, MinIO) firmada con SigV4. Solo hace falta un PUT: no se trae un cliente
// entero para eso.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5" // #nosec G501 -- Content-MD5 lo exige S3 en cubos con retención; no protege nada por sí solo
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

type s3Target struct{ endpoint, region, bucket, accessKey, secretKey string }

// uriEncode codifica como pide SigV4: todo menos letras, números, «-._~» y la barra de la ruta.
func uriEncode(s string) string {
	const hexa = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexa[c>>4])
			b.WriteByte(hexa[c&15])
		}
	}
	return b.String()
}

// objectURL es la dirección de un objeto: el cubo como subdominio en AWS y en la ruta en los demás (MinIO, R2).
func objectURL(endpoint, bucket, key string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return nil, errors.New("punto de acceso inválido") // idioma: no
	}
	path := "/" + bucket + "/" + key
	if strings.HasSuffix(u.Hostname(), ".amazonaws.com") && !strings.Contains(bucket, ".") {
		u.Host = bucket + "." + u.Host
		path = "/" + key
	}
	u.Path, u.RawPath, u.RawQuery = path, uriEncode(path), ""
	return u, nil
}

func s3Request(ctx context.Context, t s3Target, key string, body []byte, contentType string, now time.Time) (*http.Request, error) {
	u, err := objectURL(t.endpoint, t.bucket, key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(body) // #nosec G401
	req.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum[:]))
	req.Header.Set("Content-Type", contentType)
	signS3(req, hexSHA(body), t.accessKey, t.secretKey, t.region, now)
	return req, nil
}

func hexSHA(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hmacSHA(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// signS3 firma la petición (AWS Signature Version 4, servicio s3), sin parámetros en la dirección. Entran en la firma la
// máquina y todas las cabeceras que ya lleva.
func signS3(req *http.Request, payloadHash, accessKey, secretKey, region string, at time.Time) {
	date := at.UTC().Format("20060102T150405Z")
	req.Header.Set("X-Amz-Date", date)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	values := map[string]string{"host": req.URL.Host}
	names := []string{"host"}
	for k := range req.Header {
		n := strings.ToLower(k)
		values[n] = strings.TrimSpace(req.Header.Get(k))
		names = append(names, n)
	}
	slices.Sort(names)
	var headers strings.Builder
	for _, n := range names {
		headers.WriteString(n + ":" + values[n] + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), "", headers.String(), signed, payloadHash}, "\n")
	scope := date[:8] + "/" + region + "/s3/aws4_request"
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", date, scope, hexSHA([]byte(canonical))}, "\n")
	key := []byte("AWS4" + secretKey)
	for _, part := range []string{date[:8], region, "s3", "aws4_request"} {
		key = hmacSHA(key, part)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(hmacSHA(key, toSign)))
}

// s3Hints dice qué mirar ante los rechazos corrientes de un almacén.
var s3Hints = map[string]idioma.Texto{
	"AccessDenied":          textos.ProyectoBaseAAudHintAcceso,
	"InvalidAccessKeyId":    textos.ProyectoBaseAAudHintClave,
	"NoSuchBucket":          textos.ProyectoBaseAAudHintCubo,
	"RequestTimeTooSkewed":  textos.ProyectoBaseAAudHintReloj,
	"SignatureDoesNotMatch": textos.ProyectoBaseAAudHintSecreta,
}

var s3CodeRe = regexp.MustCompile(`<Code>([A-Za-z0-9]{1,60})</Code>`)

// s3ErrorCode saca solo el código de la respuesta de error (AccessDenied, NoSuchBucket…): el resto no se guarda.
func s3ErrorCode(body []byte) string {
	if m := s3CodeRe.FindSubmatch(body); m != nil {
		return string(m[1])
	}
	return ""
}
