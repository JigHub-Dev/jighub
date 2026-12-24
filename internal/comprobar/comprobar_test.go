package comprobar_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/notify"
)

func instalacion() config.Config {
	return config.Config{Mode: config.ModeSingle, BaseURL: "https://jighub.ejemplo.test", Signup: "invite",
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
}

// peor es el estado más grave de una lista y el detalle de ese resultado.
func peor(rs []comprobar.Resultado) (e comprobar.Estado, detalle string) {
	for _, r := range rs {
		if r.Estado >= e {
			e, detalle = r.Estado, r.Detalle
		}
	}
	return e, detalle
}

func TestAjustes(t *testing.T) {
	correo := notify.MailConfig{Addr: "smtp.ejemplo.test:587", From: "j@ejemplo.test"}
	casos := []struct {
		nombre string
		cambia func(*config.Config, *notify.MailConfig)
		estado comprobar.Estado
		dice   string
	}{
		{"completos", func(*config.Config, *notify.MailConfig) {}, comprobar.Bien, "https://jighub.ejemplo.test"},
		{"dirección local", func(c *config.Config, _ *notify.MailConfig) { c.BaseURL = "http://localhost:8080" }, comprobar.Aviso, "local"},
		{"dirección IP", func(c *config.Config, _ *notify.MailConfig) { c.BaseURL = "https://192.168.1.10" }, comprobar.Aviso, "passkeys"},
		{"sin https", func(c *config.Config, _ *notify.MailConfig) { c.BaseURL = "http://jighub.ejemplo.test" }, comprobar.Mal, "https"},
		{"sin proxy declarado", func(c *config.Config, _ *notify.MailConfig) { c.TrustedProxies = nil }, comprobar.Aviso, "proxy"},
		{"modo desarrollo a la vista", func(c *config.Config, _ *notify.MailConfig) { c.Dev = true }, comprobar.Mal, "JIGHUB_DEV"},
		{"correo a medias", func(_ *config.Config, m *notify.MailConfig) { m.From = "" }, comprobar.Mal, "a medias"},
		{"usuario sin contraseña", func(_ *config.Config, m *notify.MailConfig) { m.User = "ana" }, comprobar.Mal, "sin contraseña"},
		{"registro abierto sin forma de entrar", func(c *config.Config, m *notify.MailConfig) {
			c.Signup, *m = "open", notify.MailConfig{}
		}, comprobar.Mal, "nadie puede darse de alta"},
		{"registro abierto con GitHub y sin correo", func(c *config.Config, m *notify.MailConfig) {
			c.Signup, *m = "open", notify.MailConfig{}
			c.GitHub = config.OAuthApp{ClientID: "id", ClientSecret: "secreto"}
		}, comprobar.Bien, "open"},
	}
	for _, caso := range casos {
		t.Run(caso.nombre, func(t *testing.T) {
			c, m := instalacion(), correo
			caso.cambia(&c, &m)
			estado, detalle := peor(comprobar.Ajustes(c, m))
			if estado != caso.estado || !strings.Contains(detalle, caso.dice) {
				t.Fatalf("%v %q; quería %v y %q", estado, detalle, caso.estado, caso.dice)
			}
		})
	}
}

func TestClavesNoCreaNada(t *testing.T) {
	carpeta := t.TempDir()
	if r := comprobar.Claves("", carpeta); r.Estado != comprobar.Aviso {
		t.Fatalf("sin clave todavía: %+v", r)
	}
	if queda, _ := os.ReadDir(carpeta); len(queda) != 0 {
		t.Fatalf("comprobar creó %v", queda)
	}
	clave := make([]byte, 32)
	if _, err := rand.Read(clave); err != nil {
		t.Fatal(err)
	}
	buena := base64.StdEncoding.EncodeToString(clave)
	if r := comprobar.Claves(buena, carpeta); r.Estado != comprobar.Bien {
		t.Fatalf("clave buena: %+v", r)
	}
	r := comprobar.Claves("corta", carpeta)
	if r.Estado != comprobar.Mal || strings.Contains(r.Detalle, "corta") {
		t.Fatalf("clave mala, sin repetirla: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(carpeta, "secret.key"), []byte("rota"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := comprobar.Claves("", carpeta); r.Estado != comprobar.Mal {
		t.Fatalf("archivo dañado: %+v", r)
	}
}

func TestCarpetaNoDejaNada(t *testing.T) {
	carpeta := t.TempDir()
	if r := comprobar.Carpeta("Datos", carpeta); r.Estado != comprobar.Bien {
		t.Fatalf("%+v", r)
	}
	if queda, _ := os.ReadDir(carpeta); len(queda) != 0 {
		t.Fatalf("quedó %v", queda)
	}
	falta := filepath.Join(carpeta, "no-existe")
	if r := comprobar.Carpeta("Datos", falta); r.Estado != comprobar.Aviso {
		t.Fatalf("la que falta: %+v", r)
	}
	if _, err := os.Stat(falta); err == nil {
		t.Fatal("comprobar no debe crear carpetas")
	}
	archivo := filepath.Join(carpeta, "archivo")
	if err := os.WriteFile(archivo, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := comprobar.Carpeta("Datos", archivo); r.Estado != comprobar.Mal {
		t.Fatalf("un archivo no es carpeta: %+v", r)
	}
	if r := comprobar.Disco(falta); r.Estado == comprobar.Mal || !strings.Contains(r.Detalle, "GB libres") {
		t.Fatalf("el disco se mide en la carpeta que sí existe: %+v", r)
	}
}

func TestPostgresYMigraciones(t *testing.T) {
	if r := comprobar.Postgres(170004); r.Estado != comprobar.Bien {
		t.Fatalf("%+v", r)
	}
	if r := comprobar.Postgres(150010); r.Estado != comprobar.Aviso {
		t.Fatalf("%+v", r)
	}
	for nombre, caso := range map[string]struct {
		p    db.Pendientes
		dice string
		e    comprobar.Estado
	}{
		"al día":      {db.Pendientes{}, "al día", comprobar.Bien},
		"pendientes":  {db.Pendientes{Goose: []string{"a.sql"}, River: []int{7}}, "2 pendientes", comprobar.Aviso},
		"base vacía":  {db.Pendientes{BaseVacia: true, Goose: []string{"a.sql"}}, "vacía", comprobar.Aviso},
		"de otra más": {db.Pendientes{Desconocidas: []int64{9}}, "posterior", comprobar.Aviso},
	} {
		if r := comprobar.Migraciones(caso.p); r.Estado != caso.e || !strings.Contains(r.Detalle, caso.dice) {
			t.Errorf("%s: %+v", nombre, r)
		}
	}
	if r := comprobar.Dueno(0); r.Estado != comprobar.Aviso || !strings.Contains(r.Remedio, "crear-dueno") {
		t.Errorf("sin cuentas: %+v", r)
	}
}

func salud(codigo int, cuerpo string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(codigo)
		_, _ = io.WriteString(w, cuerpo)
	}
}

func TestDireccion(t *testing.T) {
	const bien = `{"db":"ok","jigd":"ok","cola":"ok"}`
	for nombre, caso := range map[string]struct {
		h    http.HandlerFunc
		e    comprobar.Estado
		dice string
	}{
		"bien":              {salud(200, bien), comprobar.Bien, "llega"},
		"respaldo atrasado": {salud(200, `{"db":"ok","jigd":"ok","respaldo":"atrasado"}`), comprobar.Aviso, "respaldo"},
		"jigd caído":        {salud(503, `{"db":"ok","jigd":"caído"}`), comprobar.Mal, "jigd caído"},
		"cola caída":        {salud(200, `{"db":"ok","jigd":"ok","cola":"caída"}`), comprobar.Mal, "cola caída"},
		"otro servidor":     {salud(200, "hola"), comprobar.Mal, "sin ser jighub"},
		"redirige":          {http.RedirectHandler("https://otro.ejemplo.test/", http.StatusFound).ServeHTTP, comprobar.Mal, "302"},
	} {
		srv := httptest.NewServer(caso.h)
		r := comprobar.Direccion(context.Background(), srv.Client(), srv.URL)
		srv.Close()
		if r.Estado != caso.e || !strings.Contains(r.Detalle, caso.dice) {
			t.Errorf("%s: %+v", nombre, r)
		}
	}
}

func TestDireccionConUnProxyQueCambiaElNombre(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/salud" {
			_, _ = io.WriteString(w, `{"db":"ok","jigd":"ok"}`)
			return
		}
		w.WriteHeader(http.StatusMisdirectedRequest)
	}))
	defer srv.Close()
	if r := comprobar.Direccion(context.Background(), srv.Client(), srv.URL); r.Estado != comprobar.Mal || !strings.Contains(r.Detalle, "421") {
		t.Fatalf("%+v", r)
	}
}

func TestSitiosEncendidosSinDominio(t *testing.T) {
	if rs := comprobar.Sitios("", 2); len(rs) != 1 || rs[0].Estado != comprobar.Aviso || !strings.Contains(rs[0].Remedio, "proxy") {
		t.Fatalf("%+v", rs)
	}
	if rs := append(comprobar.Sitios("", 0), comprobar.Sitios("paginas-ejemplo.net", 2)...); len(rs) != 0 {
		t.Fatalf("nada que avisar: %+v", rs)
	}
}

func TestDireccionConCertificadoQueNadieFirma(t *testing.T) {
	srv := httptest.NewUnstartedServer(salud(200, `{"db":"ok"}`))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	if r := comprobar.Direccion(context.Background(), &http.Client{}, srv.URL); r.Estado != comprobar.Mal || !strings.Contains(r.Detalle, "certificado") {
		t.Fatalf("%+v", r)
	}
	if r := comprobar.Direccion(context.Background(), srv.Client(), srv.URL); r.Estado != comprobar.Bien {
		t.Fatalf("con la autoridad que lo firma: %+v", r)
	}
}

// cerrado es una dirección en la que no escucha nadie.
func cerrado(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	return ln.Addr().String()
}

func TestSinLlegar(t *testing.T) {
	addr := cerrado(t)
	if r := comprobar.Direccion(context.Background(), &http.Client{}, "http://"+addr); r.Estado != comprobar.Aviso {
		t.Fatalf("desde dentro a veces no se vuelve por fuera: %+v", r)
	}
	if r := comprobar.JigdRed(context.Background(), "http://"+addr, ""); r.Estado != comprobar.Mal {
		t.Fatalf("jigd sí es necesario: %+v", r)
	}
	rs := comprobar.Correo(notify.MailConfig{Addr: addr, From: "j@ejemplo.test"}, "ana@ejemplo.test")
	if e, _ := peor(rs); e != comprobar.Mal || len(rs) != 1 {
		t.Fatalf("sin servidor no se intenta el envío: %+v", rs)
	}
}

func TestJigdRed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	if r := comprobar.JigdRed(context.Background(), srv.URL, ""); r.Estado != comprobar.Bien {
		t.Fatalf("%+v", r)
	}
	if r := comprobar.JigdRed(context.Background(), srv.URL, filepath.Join(t.TempDir(), "no-esta.pem")); r.Estado != comprobar.Mal {
		t.Fatalf("sin el certificado pedido: %+v", r)
	}
}

func TestCorreoApagado(t *testing.T) {
	if rs := comprobar.Correo(notify.MailConfig{}, ""); len(rs) != 1 || rs[0].Estado != comprobar.Aviso {
		t.Fatalf("%+v", rs)
	}
	if rs := comprobar.Correo(notify.MailConfig{}, "ana@ejemplo.test"); rs[0].Estado != comprobar.Mal {
		t.Fatalf("se pidió un envío que no puede salir: %+v", rs)
	}
}

func TestInforme(t *testing.T) {
	var b strings.Builder
	mal := comprobar.Informe(&b, []comprobar.Resultado{
		{Estado: comprobar.Bien, Nombre: "Disco", Detalle: "9 GB libres", Remedio: "no se enseña"},
		{Estado: comprobar.Mal, Nombre: "jigd", Detalle: "no contesta", Remedio: "arráncalo"},
	})
	salida := b.String()
	if mal != 1 || !strings.Contains(salida, "MAL    jigd: no contesta\n       → arráncalo\n") ||
		strings.Contains(salida, "no se enseña") || !strings.Contains(salida, "1 bien, 0 avisos, 1 mal") {
		t.Fatalf("%d:\n%s", mal, salida)
	}
}
