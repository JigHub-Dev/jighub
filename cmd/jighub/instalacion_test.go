package main

import (
	"context"
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
)

// instalacionDePrueba es una instalación entera: su base, su carpeta de datos y el proceso de jighub sobre ellas.
type instalacionDePrueba struct {
	t        *testing.T
	modo     string
	url, dir string
	addr     string
	jigd     string
}

func nuevaInstalacion(t *testing.T, modo string) *instalacionDePrueba {
	t.Helper()
	jigd := httptest.NewServer(http.HandlerFunc(jigdDePega))
	t.Cleanup(jigd.Close)
	return &instalacionDePrueba{t: t, modo: modo, url: baseDeProduccion(t), dir: t.TempDir(), addr: puertoLibre(t), jigd: jigd.URL}
}

func (p *instalacionDePrueba) env(clave string, mas ...string) []string {
	env := []string{
		procesoJighub + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + p.dir,
		"JIGHUB_MODE=" + p.modo, "JIGHUB_ADDR=" + p.addr, "JIGHUB_BASE_URL=https://jighub.test",
		"JIGHUB_DATABASE_URL=" + p.url, "JIGHUB_DB_MAX_CONNS=5",
		"JIGHUB_DATA_DIR=" + p.dir, "JIGHUB_IMPORT_DIR=" + filepath.Join(p.dir, "importaciones"),
		"JIGHUB_JIGD_URL=" + p.jigd, "JIGHUB_JIGD_PUBLIC_URL=" + p.jigd, "JIGHUB_JIGD_AUDIENCE=" + p.jigd,
		"JIGHUB_REQUIRE_DPOP=true", "JIGHUB_ORG_SLUG=arranque", "JIGHUB_DRAIN_TIMEOUT=1s", "JIGHUB_OSV=off",
	}
	if p.modo == "cloud" {
		env = append(env, "JIGHUB_SIGNUP=closed", "JIGHUB_OAUTH_DYNAMIC_REGISTRATION=false")
	}
	if clave != "" {
		env = append(env, "JIGHUB_SECRET_KEY="+clave)
	}
	return append(env, mas...)
}

// arrancar corre `jighub serve` hasta que está listo (y lo para) o hasta que sale. Devuelve si llegó a atender y su registro.
func (p *instalacionDePrueba) arrancar(clave string, mas ...string) (bool, string) {
	p.t.Helper()
	salida := filepath.Join(p.t.TempDir(), "jighub.log")
	registro, err := os.Create(salida)
	if err != nil {
		p.t.Fatal(err)
	}
	defer registro.Close()
	cmd := exec.Command(os.Args[0])
	cmd.Env, cmd.Stdout, cmd.Stderr = p.env(clave, mas...), registro, registro
	if err := cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	fin := make(chan struct{})
	go func() { _ = cmd.Wait(); close(fin) }()
	leer := func() string { b, _ := os.ReadFile(salida); return string(b) }
	cliente := &http.Client{Timeout: 5 * time.Second}
	for limite := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		select {
		case <-fin:
			return false, leer()
		default:
		}
		req, _ := http.NewRequest(http.MethodGet, "http://"+p.addr+"/listo", nil)
		req.Host = "jighub.test"
		if res, err := cliente.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-fin:
				case <-time.After(20 * time.Second):
					_ = cmd.Process.Kill()
					<-fin
				}
				return true, leer()
			}
		}
		if time.Now().After(limite) {
			_ = cmd.Process.Kill()
			<-fin
			p.t.Fatalf("ni atiende ni sale:\n%s", leer())
		}
	}
}

func (p *instalacionDePrueba) debeAtender(que, clave string, mas ...string) string {
	p.t.Helper()
	atendio, registro := p.arrancar(clave, mas...)
	if !atendio {
		p.t.Fatalf("%s: tiene que arrancar:\n%s", que, registro)
	}
	return registro
}

func (p *instalacionDePrueba) noDebeAtender(que, clave, dice string) {
	p.t.Helper()
	antes, archivos := p.foto(), p.archivos()
	atendio, registro := p.arrancar(clave)
	if atendio {
		p.t.Fatalf("%s: no tiene que arrancar:\n%s", que, registro)
	}
	if !strings.Contains(registro, dice) || !strings.Contains(registro, "No se cambió nada") {
		p.t.Fatalf("%s: el mensaje no dice %q:\n%s", que, dice, registro)
	}
	if clave != "" && strings.Contains(registro, clave) {
		p.t.Fatalf("%s: el registro enseña la clave", que)
	}
	if despues := p.foto(); despues != antes {
		p.t.Fatalf("%s: la base cambió:\nantes:\n%s\ndespués:\n%s", que, antes, despues)
	}
	if despues := p.archivos(); !slices.Equal(despues, archivos) {
		p.t.Fatalf("%s: la carpeta de datos cambió: %v y antes %v", que, despues, archivos)
	}
}

// admin corre `jighub admin …` como en la terminal.
func (p *instalacionDePrueba) admin(clave string, args ...string) (string, error) {
	p.t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"admin"}, args...)...)
	cmd.Env = append(p.env(clave), procesoOrden+"=1")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (p *instalacionDePrueba) pool() (*pgxpool.Pool, context.Context) {
	p.t.Helper()
	ctx := rls.Maintenance(context.Background(), "prueba del arranque")
	pool, err := db.ConnectCloud(ctx, p.url)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(pool.Close)
	return pool, ctx
}

func (p *instalacionDePrueba) sql(q string, args ...any) {
	p.t.Helper()
	pool, ctx := p.pool()
	defer pool.Close()
	if _, err := pool.Exec(ctx, q, args...); err != nil {
		p.t.Fatalf("%v\n%s", err, q)
	}
}

// foto resume todas las tablas, columnas y filas de la base: dos fotos iguales es que no se escribió nada.
func (p *instalacionDePrueba) foto() string {
	p.t.Helper()
	pool, ctx := p.pool()
	defer pool.Close()
	rows, err := pool.Query(ctx, `SELECT table_name, string_agg(column_name, ',' ORDER BY ordinal_position) FROM information_schema.columns
		WHERE table_schema = 'public' GROUP BY 1 ORDER BY 1`)
	if err != nil {
		p.t.Fatal(err)
	}
	var tablas [][2]string
	for rows.Next() {
		var t [2]string
		if err := rows.Scan(&t[0], &t[1]); err != nil {
			p.t.Fatal(err)
		}
		tablas = append(tablas, t)
	}
	rows.Close()
	var foto strings.Builder
	for _, t := range tablas {
		var suma string
		if err := pool.QueryRow(ctx, `SELECT count(*) || ' ' || coalesce(md5(string_agg(f::text, E'\n' ORDER BY f::text)), '') FROM "`+t[0]+`" f`).Scan(&suma); err != nil {
			p.t.Fatal(err)
		}
		foto.WriteString(t[0] + "(" + t[1] + ") " + suma + "\n")
	}
	return foto.String()
}

// archivos son los de la carpeta de datos; la de recepción la crea cualquier arranque antes de mirar nada.
func (p *instalacionDePrueba) archivos() []string {
	p.t.Helper()
	var hay []string
	err := filepath.WalkDir(p.dir, func(ruta string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			hay = append(hay, strings.TrimPrefix(ruta, p.dir))
		}
		return err
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return hay
}

const procesoOrden = "PRUEBA_DE_UNA_ORDEN"

func otraClave(t *testing.T) string {
	return base64.StdEncoding.EncodeToString(aleatorio(t, 32))
}

var codigoEnElRegistro = regexp.MustCompile(`código=([0-9a-f]{20}) dirección=https://jighub\.test/registro`)

// De una instalación nueva a una con dueño, y después: otra clave, ninguna, la base vacía y las salidas dichas a propósito.
func TestArranqueConLaBaseYLaClaveDeLaInstalacion(t *testing.T) {
	for _, modo := range []string{"single", "cloud"} {
		t.Run(modo, func(t *testing.T) {
			p := nuevaInstalacion(t, modo)
			clave, mala := otraClave(t), otraClave(t)

			registro := p.debeAtender("instalación nueva", clave)
			m := codigoEnElRegistro.FindStringSubmatch(registro)
			if m == nil {
				t.Fatalf("sin cuentas, el registro dice dónde se crea la primera y con qué código:\n%s", registro)
			}
			if out, err := p.admin(clave, "codigo-registro"); err != nil || strings.TrimSpace(out) != "https://jighub.test/registro?codigo="+m[1] {
				t.Fatalf("codigo-registro: %v %s", err, out)
			}
			p.debeAtender("reinicio sin cuentas", clave)

			if out, err := p.admin(clave, "crear-dueno", "ana"); err != nil {
				t.Fatalf("crear-dueno: %v\n%s", err, out)
			}
			registro = p.debeAtender("reinicio con dueño", clave)
			if codigoEnElRegistro.MatchString(registro) {
				t.Fatalf("con cuentas no se enseña ningún código:\n%s", registro)
			}
			if _, err := p.admin(clave, "codigo-registro"); err == nil {
				t.Fatal("con cuentas no hay código que dar")
			}

			p.noDebeAtender("otra clave", mala, "no es la de esta instalación")
			if modo == "single" {
				p.noDebeAtender("sin clave", "", "no hay clave")
			} else { // en cloud la pide antes la configuración
				antes := p.foto()
				if atendio, out := p.arrancar(""); atendio || !strings.Contains(out, "define JIGHUB_SECRET_KEY") {
					t.Fatalf("sin clave: %v\n%s", atendio, out)
				}
				if p.foto() != antes {
					t.Fatal("sin clave se escribió en la base")
				}
			}
			for _, orden := range [][]string{{"rotar-claves"}, {"claves", "renovar", "baja-correo"}, {"migrar"}} {
				antes := p.foto()
				if out, err := p.admin(mala, orden...); err == nil || !strings.Contains(out, "no es la de esta instalación") {
					t.Fatalf("%v con otra clave: %v\n%s", orden, err, out)
				}
				if p.foto() != antes {
					t.Fatalf("%v con otra clave escribió en la base", orden)
				}
			}

			// El cambio de clave: en marcha, con la de antes declarada, y ya solo con la nueva.
			nueva := otraClave(t)
			p.debeAtender("cambiando de clave", nueva, "JIGHUB_SECRET_KEY_ANTERIOR="+clave)
			if out, err := p.admin(clave, "rotar-secreto"); err == nil {
				t.Fatalf("sin clave nueva no se cambia: %s", out)
			}
			cmd := exec.Command(os.Args[0], "admin", "rotar-secreto")
			cmd.Env = append(p.env(nueva, "JIGHUB_SECRET_KEY_ANTERIOR="+clave), procesoOrden+"=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("rotar-secreto: %v\n%s", err, out)
			}
			p.debeAtender("clave ya cambiada", nueva)
			p.noDebeAtender("la clave de antes del cambio", clave, "no es la de esta instalación")

			// La base vacía sobre la carpeta de datos de una instalación con cuentas.
			llena := p.url
			p.url = baseDeProduccion(t)
			p.noDebeAtender("base vacía", nueva, "no tiene ninguna cuenta")
			if out, err := p.admin(nueva, "crear-dueno", "ana"); err == nil {
				t.Fatalf("crear-dueno en una base que no es la suya: %s", out)
			}
			p.url = llena
			p.debeAtender("la base de vuelta (restauración)", nueva)
			if out, err := p.admin(nueva, "empezar-de-cero", "--confirmar"); err == nil {
				t.Fatalf("con cuentas no se empieza de cero: %s", out)
			}
			p.url = baseDeProduccion(t)
			if out, err := p.admin(nueva, "empezar-de-cero"); err == nil {
				t.Fatalf("sin --confirmar no hace nada: %s", out)
			}
			p.noDebeAtender("sin confirmar sigue igual", nueva, "empezar-de-cero --confirmar")
			if out, err := p.admin(nueva, "empezar-de-cero", "--confirmar"); err != nil {
				t.Fatalf("empezar-de-cero: %v\n%s", err, out)
			}
			registro = p.debeAtender("de cero a propósito", nueva)
			if !codigoEnElRegistro.MatchString(registro) {
				t.Fatalf("de cero, la primera cuenta vuelve a pedir código:\n%s", registro)
			}

			// La clave perdida para siempre: solo se sigue diciéndolo.
			p.url = llena
			p.debeAtender("la base de antes", nueva)
			perdida := otraClave(t)
			if out, err := p.admin(nueva, "clave-perdida", "--confirmar"); err == nil {
				t.Fatalf("con la clave buena no hay nada perdido: %s", out)
			}
			p.noDebeAtender("clave perdida sin decirlo", perdida, "clave-perdida --confirmar")
			if out, err := p.admin(perdida, "clave-perdida", "--confirmar"); err != nil {
				t.Fatalf("clave-perdida: %v\n%s", err, out)
			}
			p.debeAtender("después de darla por perdida", perdida)
		})
	}
}

// Sin JIGHUB_SECRET_KEY la clave es secret.key: se crea al instalar y, si falta después, no se crea otra.
func TestArranqueConLaClaveEnLaCarpetaDeDatos(t *testing.T) {
	p := nuevaInstalacion(t, "single")
	p.debeAtender("instalación nueva", "")
	archivo := filepath.Join(p.dir, "secret.key")
	guardada, err := os.ReadFile(archivo)
	if err != nil {
		t.Fatal(err)
	}
	p.debeAtender("reinicio", "")
	if err := os.Remove(archivo); err != nil {
		t.Fatal(err)
	}
	p.noDebeAtender("sin secret.key", "", "no hay clave")
	if err := os.WriteFile(archivo, guardada, 0o600); err != nil {
		t.Fatal(err)
	}
	p.debeAtender("repuesto", "")
}

// Actualizar desde la versión anterior con la clave que no es no migra nada; con la buena, migra y atiende. Sin nada
// cifrado, cualquier clave vale.
func TestActualizarPideLaClaveDeLaInstalacion(t *testing.T) {
	p := nuevaInstalacion(t, "cloud")
	sembrarVersionAnterior(t, p.url)
	clave := otraClave(t)
	maestra, err := base64.StdEncoding.DecodeString(clave)
	if err != nil {
		t.Fatal(err)
	}
	sellado, err := secretbox.Seal(maestra, "kid-de-antes", aleatorio(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	p.sql("INSERT INTO signing_keys (kid, alg, public_key, private_wrapped) VALUES ('kid-de-antes', 'Ed25519', $1, $2)", aleatorio(t, 32), sellado)
	p.noDebeAtender("actualizar con otra clave", otraClave(t), "no es la de esta instalación")
	p.debeAtender("actualizar con la buena", clave)

	sinNada := nuevaInstalacion(t, "cloud")
	sembrarVersionAnterior(t, sinNada.url)
	sinNada.debeAtender("versión anterior sin nada cifrado", otraClave(t))
}

// «admin comprobar-arranque» dice si la versión arrancaría sin escribir nada: ni la base ni la carpeta de datos cambian,
// tampoco cuando dice que sí, y con otra clave, sin clave o sobre una base vacía que no es la suya, falla.
func TestComprobarArranqueNoEscribeYFallaConOtraClave(t *testing.T) {
	for _, modo := range []string{"single", "cloud"} {
		t.Run(modo, func(t *testing.T) {
			p := nuevaInstalacion(t, modo)
			clave, mala := otraClave(t), otraClave(t)
			comprobar := func(que, clave, dice string) {
				t.Helper()
				antes, archivos := p.foto(), p.archivos()
				out, err := p.admin(clave, "comprobar-arranque")
				if dice == "" && (err != nil || !strings.Contains(out, "valen para arrancar")) {
					t.Fatalf("%s: tiene que decir que arrancaría: %v\n%s", que, err, out)
				}
				if dice != "" && (err == nil || !strings.Contains(out, dice)) {
					t.Fatalf("%s: tiene que fallar diciendo %q: %v\n%s", que, dice, err, out)
				}
				if clave != "" && strings.Contains(out, clave) {
					t.Fatalf("%s: la salida enseña la clave", que)
				}
				if p.foto() != antes {
					t.Fatalf("%s: la base cambió", que)
				}
				if despues := p.archivos(); !slices.Equal(despues, archivos) {
					t.Fatalf("%s: la carpeta de datos cambió: %v y antes %v", que, despues, archivos)
				}
			}
			comprobar("sin migrar nada todavía", clave, "")

			p.debeAtender("instalación nueva", clave)
			if out, err := p.admin(clave, "crear-dueno", "ana"); err != nil {
				t.Fatalf("crear-dueno: %v\n%s", err, out)
			}
			p.debeAtender("reinicio con dueño", clave)
			comprobar("la clave buena", clave, "")
			comprobar("otra clave", mala, "no es la de esta instalación")
			if modo == "single" {
				comprobar("sin clave", "", "no hay clave")
			}
			llena := p.url
			p.url = baseDeProduccion(t)
			comprobar("base vacía", clave, "no tiene ninguna cuenta")
			p.url = llena
		})
	}
}
