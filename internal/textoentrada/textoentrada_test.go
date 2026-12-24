package textoentrada

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/iotest"
)

func TestDireccion(t *testing.T) {
	for raw, want := range map[string]bool{
		"q=a+b&x=%C3%B1": true, "q=100%&y=%zz": true, "q=": true,
		"q=a%00b": false, "q=%ff": false, "q=%C3": false, "q=%C3&%B1=1": false, "%00=1": false, "q=a\x00": false,
	} {
		if got := ValidEncoded(raw); got != want {
			t.Errorf("%q: %v", raw, got)
		}
	}
	if Valid("/a\x00b") || Valid("/a\xff") || !Valid("/año") {
		t.Error("ruta")
	}
}

// parse lee el formulario como la web, entero y byte a byte, y dice si pasó.
func parse(t *testing.T, contentType string, body []byte) bool {
	t.Helper()
	var got [2]bool
	for i := range got {
		var src io.Reader = bytes.NewReader(body)
		if i == 1 {
			src = iotest.OneByteReader(src)
		}
		bad := false
		wrapped, checked := Body(contentType, io.NopCloser(src), func() { bad = true })
		if !checked {
			t.Fatalf("%s: no se mira", contentType)
		}
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Body = wrapped
		r.Header.Set("Content-Type", contentType)
		err := r.ParseForm() // ParseMultipartForm se traga su error si el cuerpo es urlencoded
		if err == nil {
			err = r.ParseMultipartForm(1 << 20)
		}
		if errors.Is(err, http.ErrNotMultipart) {
			err = nil
		}
		if bad == (err == nil) {
			t.Fatalf("aviso %v, error %v", bad, err)
		}
		got[i] = !bad
	}
	if got[0] != got[1] {
		t.Fatalf("entero y a trozos no coinciden: %v", got)
	}
	return got[0]
}

func TestFormulario(t *testing.T) {
	const kind = "application/x-www-form-urlencoded"
	for body, want := range map[string]bool{
		"titulo=a%C3%B1o&cuerpo=x": true, "titulo=a%00b": false, "titulo=ok&cuerpo=%ff": false, "cuerpo=%C3": false,
	} {
		if got := parse(t, kind, []byte(body)); got != want {
			t.Errorf("%q: %v", body, got)
		}
	}
}

func TestMultipart(t *testing.T) {
	for _, c := range []struct {
		field, file string
		want        bool
	}{
		{"año", "\x00\xff\r\n--binario", true},
		{"a\x00b", "bien", false},
		{"a\xff", "bien", false},
		{"", "\x00", true},
	} {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, _ := m.CreateFormFile("archivo", "foto.png")
		_, _ = io.WriteString(f, c.file)
		_ = m.WriteField("motivo", c.field)
		f, _ = m.CreateFormFile("otro", "datos.bin")
		_, _ = f.Write([]byte{0, 0xfe})
		_ = m.Close()
		if got := parse(t, m.FormDataContentType(), b.Bytes()); got != c.want {
			t.Errorf("%q: %v", c.field, got)
		}
	}
}

func TestOtrosCuerposNoSeTocan(t *testing.T) {
	for _, kind := range []string{"", "application/octet-stream", "application/x-git-receive-pack-request"} {
		if _, checked := Body(kind, http.NoBody, nil); checked {
			t.Errorf("%q se mira", kind)
		}
	}
}

func TestJSONConNulo(t *testing.T) {
	for in, bad := range map[string]bool{
		`{"body":"a\u0000b"}`: true, `{"body":"\\\u0000"}`: true,
		`{"body":"a\\u0000b"}`: false, `{"body":"a\u000Ab 0000"}`: false,
	} {
		j := &jsonNUL{}
		ok := true
		for i := 0; i < len(in) && ok; i++ { // partido byte a byte
			ok = j.write([]byte{in[i]})
		}
		if ok == bad {
			t.Errorf("%s: %v", in, ok)
		}
	}
}
