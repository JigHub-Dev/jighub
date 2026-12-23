package terminal

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// conRemoto es un repositorio ya subido a jighub, con un «origin» de git al que hacer push.
func conRemoto(t *testing.T) *jighubDePrueba {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("el gancho es de sh")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	j := nuevoJighubDePrueba(t)
	origen := filepath.Join(t.TempDir(), "origen.git")
	j.ok(j.repo, "init", "-q", "--bare", origen)
	j.ok(j.repo, "remote", "add", "origin", origen)
	j.ok(j.repo, "push", "-q", "origin", "main")
	return j
}

// gancho corre jh con un reloj que avanza al dormir; alDormir hace de lo que pasa mientras tanto.
func (j *jighubDePrueba) gancho(programa string, alDormir func(), quiere int, args ...string) string {
	j.t.Helper()
	var salida, errores bytes.Buffer
	ahora := time.Unix(1_700_000_000, 0)
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores, Jig: j.jig,
		Programa: programa, Ahora: func() time.Time { return ahora },
		Dormir: func(_ context.Context, d time.Duration) error {
			ahora = ahora.Add(d)
			if alDormir != nil {
				alDormir()
			}
			return nil
		},
		Var: func(k string) string {
			if k == variableConfig {
				return j.sesion
			}
			return ""
		}})
	todo := salida.String() + errores.String()
	if code != quiere {
		j.t.Fatalf("jh %v: salió %d, quería %d\n%s", args, code, quiere, todo)
	}
	return todo
}

func TestElGanchoSeInstalaSinPisarYSeQuita(t *testing.T) {
	j := conRemoto(t)
	ruta := filepath.Join(j.repo, ".git", "hooks", "pre-push")
	llamado := filepath.Join(t.TempDir(), "llamado")
	programa := filepath.Join(t.TempDir(), "jh de prueba")
	if err := os.WriteFile(programa, []byte("#!/bin/sh\necho \"$@\" > '"+llamado+".tmp' && mv '"+llamado+".tmp' '"+llamado+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	contiene(t, j.gancho(programa, nil, salidaBien, "gancho", "instalar", j.repo), "ana/tienda", "gancho quitar")
	info, err := os.Stat(ruta)
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("sin gancho que se pueda ejecutar: %v", err)
	}
	j.gancho(programa, nil, salidaBien, "gancho", "instalar", j.repo) // repetir lo deja igual

	// Un push de verdad lo arranca en segundo plano y no falla por él.
	j.confirma("c.txt", "c\n", "tercera")
	j.ok(j.repo, "push", "-q", "origin", "main")
	var args []byte
	for range 500 {
		if args, err = os.ReadFile(llamado); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	contiene(t, string(args), "gancho correr origin . --servidor http://127.0.0.1")

	// Uno cambiado a mano no se borra ni se reescribe; uno ajeno, tampoco.
	nuestro, _ := os.ReadFile(ruta)
	for _, texto := range []string{string(nuestro) + "echo mio\n", "#!/bin/sh\necho ajeno\n"} {
		if err := os.WriteFile(ruta, []byte(texto), 0o700); err != nil {
			t.Fatal(err)
		}
		contiene(t, j.gancho(programa, nil, salidaChoque, "gancho", "instalar", j.repo), "gancho correr")
		j.gancho(programa, nil, salidaChoque, "gancho", "quitar", j.repo)
		if queda, _ := os.ReadFile(ruta); string(queda) != texto {
			t.Errorf("se tocó: %s", queda)
		}
	}
	if err := os.WriteFile(ruta, nuestro, 0o700); err != nil {
		t.Fatal(err)
	}
	contiene(t, j.gancho(programa, nil, salidaBien, "gancho", "quitar", j.repo), "quitado")
	if _, err := os.Stat(ruta); !os.IsNotExist(err) {
		t.Errorf("sigue ahí: %v", err)
	}
	contiene(t, j.gancho(programa, nil, salidaBien, "gancho", "quitar", j.repo), "No había")

	// Con core.hooksPath los ganchos son de otro sitio: no se escribe en él.
	j.ok(j.repo, "config", "core.hooksPath", "mis-ganchos")
	contiene(t, j.gancho(programa, nil, salidaChoque, "gancho", "instalar", j.repo), "core.hooksPath")
	if _, err := os.Stat(filepath.Join(j.repo, "mis-ganchos")); !os.IsNotExist(err) {
		t.Errorf("creó la carpeta: %v", err)
	}
}

func TestElGanchoNoSeInstalaSinHaberSubido(t *testing.T) {
	j := conRemoto(t)
	if err := os.RemoveAll(filepath.Join(j.repo, ".git", "jighub")); err != nil {
		t.Fatal(err)
	}
	contiene(t, j.gancho("jh", nil, salidaNoExiste, "gancho", "instalar", j.repo), "jh subir")
	if _, err := os.Stat(filepath.Join(j.repo, ".git", "hooks", "pre-push")); !os.IsNotExist(err) {
		t.Errorf("instaló igual: %v", err)
	}
}

func TestElGanchoSubeSoloCuandoElPushLlega(t *testing.T) {
	j := conRemoto(t)
	marca := filepath.Join(j.repo, ".git", "jighub", falloGancho)
	j.confirma("c.txt", "c\n", "tercera")

	// El push no llega: se espera y no se sube.
	antes := j.subidas
	contiene(t, j.gancho("", nil, salidaBien, "gancho", "correr", "origin", j.repo), "no se sube nada")
	if j.subidas != antes {
		t.Fatal("subió algo que git no mandó")
	}

	// Llega mientras espera: se sube.
	empujado := false
	j.gancho("", func() {
		if !empujado {
			empujado = true
			j.ok(j.repo, "push", "-q", "--no-verify", "origin", "main")
		}
	}, salidaBien, "gancho", "correr", "origin", j.repo)
	if j.subidas != antes+1 {
		t.Fatal("no subió")
	}
	j.mismoContenido()
	if _, err := os.Stat(marca); !os.IsNotExist(err) {
		t.Errorf("quedó marca de fallo: %v", err)
	}

	// Una dirección en lugar de un remoto con nombre: no se adivina.
	contiene(t, j.gancho("", nil, salidaBien, "gancho", "correr", "https://otro.example.com/r.git", j.repo), "subir .")

	// Si la subida falla queda la marca que enseña el siguiente push.
	j.cambioEnJighub("d.txt", "d\n", "desde la web")
	j.confirma("e.txt", "e\n", "cuarta")
	j.ok(j.repo, "push", "-q", "--no-verify", "origin", "main")
	j.gancho("", nil, salidaChoque, "gancho", "correr", "origin", j.repo)
	if _, err := os.Stat(marca); err != nil {
		t.Errorf("sin marca de fallo: %v", err)
	}
}
