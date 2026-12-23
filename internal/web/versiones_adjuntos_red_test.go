package web_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/web"
)

const attachPath = "/equipo/jig/versiones/v1/adjuntos"

// Con un servidor de verdad: quien declara más cuerpo del que manda y se calla no se queda con ningún sitio de adjuntos, recibe
// respuesta, y otra cuenta puede subir.
func TestAttachSlotsAreFreedWhenTheUploaderGoesQuiet(t *testing.T) {
	// Los dos plazos que vencen. Con sitio de sobra para abrir las ocho conexiones y la subida de más antes del primero.
	const wait = 1500 * time.Millisecond
	t.Cleanup(web.ShortenUploadsForTest(wait, 4)) // en la instalación de una empresa su única organización llena los 8 sitios
	// El servidor de la prueba hace de su propio proxy: cada cuenta llega con la dirección que dice X-Forwarded-For.
	e := newEnv(t, func(c *config.Config) {
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
	})
	e.login(t)
	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	org, err := e.q.GetOrgBySlug(t.Context(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	for i := range 6 {
		handle := fmt.Sprintf("sube%d", i)
		u, err := e.q.CreateUser(t.Context(), store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(t.Context(), store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		e.sessionFor(t, u.ID)
		cookies = append(cookies, e.cookie)
	}
	ts := httptest.NewUnstartedServer(e.h)
	ts.Config.ReadTimeout = 2 * time.Minute
	ts.Start()
	t.Cleanup(ts.Close) // después de cerrar las conexiones, que se registran luego

	// Ocho conexiones de cinco cuentas, cada una desde su dirección, que declaran missing bytes más de los que mandan.
	owners := []int{0, 0, 1, 1, 2, 2, 3, 4}
	quiet := func(i int, sent string, missing int) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", ts.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * wait))
		ck := cookies[owners[i]]
		_, err = fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: localhost:8080\r\nOrigin: http://localhost:8080\r\nCookie: %s=%s\r\n"+
			"X-Forwarded-For: 203.0.113.%d\r\nContent-Type: multipart/form-data; boundary=X\r\nContent-Length: %d\r\n\r\n%s",
			attachPath, ck.Name, ck.Value, i+1, len(sent)+missing, sent)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	answer := func(c net.Conn, status int, want string) {
		t.Helper()
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("sin respuesta: %v", err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || !strings.Contains(string(b), want) {
			t.Fatalf("respondió %d (%v), quería %d con %q", resp.StatusCode, err, status, want)
		}
		if status == http.StatusSeeOther && (resp.Header.Get("Location") != "/equipo/jig/versiones/v1" || len(resp.Cookies()) == 0) {
			t.Fatalf("redirección sin destino o sin aviso: %v", resp.Header)
		}
	}
	upload := func(name string) int {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("archivo", name)
		_, _ = io.WriteString(fw, "contenido")
		_ = mw.Close()
		r, _ := http.NewRequest(http.MethodPost, ts.URL+attachPath, &body)
		r.Host = "localhost:8080"
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.Header.Set("Origin", "http://localhost:8080")
		r.Header.Set("X-Forwarded-For", "198.51.100.9")
		r.AddCookie(cookies[5])
		client := &http.Client{Timeout: 5 * wait, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	inFlight := func(n int, within time.Duration) {
		t.Helper()
		for end := time.Now().Add(within); e.srv.AttachingForTest() != n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("subidas con sitio: %d, quería %d", e.srv.AttachingForTest(), n)
			}
		}
	}
	part := func(name string) string {
		return "--X\r\nContent-Disposition: form-data; name=\"archivo\"; filename=\"" + name + "\"\r\n\r\nhola"
	}

	// Calladas a medias: ocupan los ocho sitios hasta que vence su plazo.
	var conns []net.Conn
	for i := range owners {
		sent := ""
		if i%2 == 1 {
			sent = part(uuid.NewString())
		}
		conns = append(conns, quiet(i, sent, 1000))
		inFlight(i+1, wait/2)
	}
	if code := upload("llena.bin"); code != http.StatusTooManyRequests {
		t.Fatalf("con los ocho sitios ocupados: %d", code)
	}
	for _, c := range conns {
		answer(c, http.StatusRequestTimeout, "demasiado despacio")
	}
	inFlight(0, wait)
	if code := upload("novena.bin"); code != http.StatusSeeOther {
		t.Fatalf("la novena no entra: %d", code)
	}

	// Calladas después del final del formulario: el sitio se suelta al acabar de leer, antes de poder contestar.
	conns = nil
	for i := range owners {
		if i%2 == 0 {
			conns = append(conns, quiet(i, "--X--\r\n", 100))
		} else {
			conns = append(conns, quiet(i, part(fmt.Sprintf("entero%d.bin", i))+"\r\n--X--\r\n", 100))
		}
	}
	time.Sleep(wait / 8)
	inFlight(0, wait/2)
	if code := upload("otra.bin"); code != http.StatusSeeOther {
		t.Fatalf("la novena no entra: %d", code)
	}
	for i, c := range conns {
		if i%2 == 0 {
			answer(c, http.StatusUnprocessableEntity, "Elige al menos un archivo")
		} else {
			answer(c, http.StatusSeeOther, "")
		}
	}
	if w := e.get(t, "/equipo/jig/versiones/v1"); !strings.Contains(w.Body.String(), "entero7.bin") || !strings.Contains(w.Body.String(), "novena.bin") {
		t.Fatal("faltan adjuntos que se dieron por guardados")
	}
}

// Lo que no es archivo tiene poco sitio, y un corte no enseña el error de dentro.
func TestAttachFormLimitsWhatIsNotAFile(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	send := func(body, status int, raw string, want string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+attachPath, strings.NewReader(raw))
		r.Header.Set("Content-Type", "multipart/form-data; boundary=X")
		r.Header.Set("Origin", "http://localhost:8080")
		r.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), "EOF") {
			t.Fatalf("caso %d: %d, quería %d con %q", body, w.Code, status, want)
		}
	}
	field := func(name, value string) string {
		return "--X\r\nContent-Disposition: form-data; name=\"" + name + "\"\r\n\r\n" + value + "\r\n"
	}
	const extra = "además de los archivos"
	send(1, http.StatusRequestEntityTooLarge, field("nota", strings.Repeat("a", 64<<10))+"--X--\r\n", extra)
	send(2, http.StatusRequestEntityTooLarge, field("archivo", strings.Repeat("a", 64<<10))+"--X--\r\n", extra)
	send(3, http.StatusRequestEntityTooLarge, strings.Repeat(field("n", "1"), 9)+"--X--\r\n", extra)
	send(4, http.StatusRequestEntityTooLarge, strings.Repeat("relleno\r\n", 8<<10)+"--X--\r\n", extra)
	send(5, http.StatusInternalServerError, "--X\r\nContent-Disposition: form-data; name=\"archivo\"; filename=\"a.bin\"\r\n\r\nmedio", "se cortó antes de terminar. Inténtalo de nuevo.")

	// Muchos archivos pequeños no gastan el sitio de lo demás.
	files := map[string][]byte{}
	for i := range 40 {
		files[fmt.Sprintf("f%02d.txt", i)] = []byte("x")
	}
	if w := e.postFiles(t, attachPath, files); w.Code != http.StatusSeeOther {
		t.Fatalf("40 archivos pequeños: %d", w.Code)
	}
}
