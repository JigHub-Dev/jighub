package motivo

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

func TestLimpio(t *testing.T) {
	// Lo que se guardaba antes: nada de lo de dentro sale.
	for _, raw := range []string{
		"git falló: fatal: could not create work tree dir '/var/lib/jighub/importar/x'",
		"Falló un intento: git falló: error: algo en /tmp/jighub",
		"No se pudo hablar con el servidor de git (fatal: unable to access: Could not connect to 127.0.0.1:41233). Se reintenta solo; también puedes reanudar a mano.",
		"Fallo inesperado: ERROR: duplicate key value (SQLSTATE 23505)",
		"Fallo inesperado: Get \"https://api.github.com\": x509: certificate signed by unknown authority",
		"git log: exit status 128: fatal: bad object",
		"mkdir /var/lib/jighub/espejos: permission denied",
		"Reintentando en un momento: No se pudo preparar el clon del espejo: git init: exit status 1",
		"jighub no puede leer el espejo git de jig (/srv/jig/mirrors/app.git): hace falta un disco común (petición E1 en docs/PETICIONES-A-JIG.md).",
		"no pude hablar con GitHub: dial tcp 10.0.0.7:443: connect: connection refused",
		"jigd git_import: Internal: open /home/jig/store: no such file",
		"No se pudo traer: failed to connect to `user=jighub database=jighub`",
	} {
		got := Limpio(raw)
		for _, bad := range []string{"/var/", "/tmp", "/srv/", "/home/", "127.0.0.1", "10.0.0.7", "SQLSTATE", "exit status", "fatal:", "jigd ", "E1", "database="} {
			if strings.Contains(got, bad) {
				t.Errorf("Limpio(%q) = %q, todavía lleva %q", raw, got, bad)
			}
		}
		if got == "" {
			t.Errorf("Limpio(%q) se quedó sin motivo", raw)
		}
		if again := Limpio(got); again != got {
			t.Errorf("Limpio no es estable: %q y luego %q", got, again)
		}
	}
	// Lo escrito para la persona sale igual.
	for _, ok := range []string{
		"",
		"La rama «main» no existe en ese repositorio.",
		"Clonando https://github.com/tmp/var.git",
		"Clonando git@github.com:organizacion/proyecto.git",
		"«10.0.0.5» es una máquina de red interna.",
		"El servidor de git rechazó el token: revisa que no haya vencido y que tenga permiso de lectura sobre ese repositorio. Pega uno nuevo y reanuda.",
		"No entró: solo se versiona código fuente. web/app/data/x.bin no es código. Arreglo: bórralo.",
		"GitHub respondió 502: Bad gateway",
		"Sin novedades en el origen.",
		"Fallo inesperado: falló algo en jighub; el detalle quedó en el registro del servidor",
	} {
		if got := Limpio(ok); got != ok {
			t.Errorf("Limpio(%q) = %q", ok, got)
		}
	}
	if got := Limpio("Clonando https://usuario:ghp_secreto@github.com/a/b"); got != "Clonando https://github.com/a/b" {
		t.Errorf("la credencial sigue en la dirección: %q", got)
	}
}

func TestDe(t *testing.T) {
	const fallback = "No se pudo."
	if got := De(errors.New("La cuenta que lo pidió ya no existe."), fallback); got != "La cuenta que lo pidió ya no existe." {
		t.Errorf("un motivo escrito para la persona: %q", got)
	}
	for _, err := range []error{
		&fs.PathError{Op: "open", Path: "relativo", Err: fs.ErrPermission},
		fmt.Errorf("guardar: %w", &fs.PathError{Op: "open", Path: "x", Err: fs.ErrNotExist}),
		errors.New("git rev-parse: exit status 128"),
	} {
		if got := De(err, fallback); got != fallback {
			t.Errorf("De(%v) = %q", err, got)
		}
	}
}
