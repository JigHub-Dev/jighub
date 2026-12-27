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

// jigLento pone en el PATH un jig que hace lo del guion y devuelve una petición que lo corre.
func jigLento(t *testing.T, guion string) (*peticion, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("el jig falso es un guion de sh")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "jig"), []byte("#!/bin/sh\n"+guion), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s, c := silencioJig, cadaAvance
	silencioJig, cadaAvance = 150*time.Millisecond, time.Hour
	t.Cleanup(func() { silencioJig, cadaAvance = s, c })
	var salida, errores bytes.Buffer
	ocultos := &secretos{}
	return &peticion{ctx: context.Background(), e: &Entorno{Var: func(string) string { return "" }}, ocultos: ocultos,
		out: filtro{w: &salida, ocultos: ocultos}, err: filtro{w: &errores, ocultos: ocultos, errores: true}}, &salida, &errores
}

func TestJigConAvance(t *testing.T) {
	p, salida, errores := jigLento(t, `
for n in 1 2 3 4; do echo "{\"progress\":{\"sent_bytes\":${n}500000,\"objects\":$n,\"of\":4}}" >&2; done
echo 'aviso de jig eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJ4In0.firma' >&2
sleep 0.6
printf 'a medias' >&2
echo '{"ok":true,"result":{"tx":3}}'
`)
	r, err := p.jigConAvance("subiendo la historia", "--server", "https://jig.example.com", "git", "upload", ".", "--project", "x")
	if err != nil || string(r) != `{"tx":3}` || salida.Len() != 0 {
		t.Fatalf("%s %v %q", r, err, salida)
	}
	dicho := errores.String()
	for _, quiere := range []string{"Subiendo: 1 de 4 objetos, 1.5 MB enviados\n", "Subiendo: 4 de 4 objetos, 4.5 MB enviados\n",
		"aviso de jig [oculto]\n", "jh: sigue subiendo la historia (", "a medias\n"} {
		if !strings.Contains(dicho, quiere) {
			t.Fatalf("falta %q en:\n%s", quiere, dicho)
		}
	}
	if strings.Contains(dicho, "3 de 4") || strings.Contains(dicho, "progress") {
		t.Fatalf("avance sin frenar o sin traducir:\n%s", dicho)
	}
}

func TestJigConAvanceElMotivoNoLlevaElAvance(t *testing.T) {
	p, _, _ := jigLento(t, `
echo '{"progress":{"sent_bytes":1,"objects":1,"of":2}}' >&2
echo 'jig: no hay sesión' >&2
exit 3
`)
	_, err := p.jigConAvance("subiendo la historia", "--server", "https://jig.example.com", "git", "upload", ".", "--project", "x")
	if err == nil || err.Error() != "jig: no hay sesión" {
		t.Fatalf("%v", err)
	}
}

// El motivo que jig solo dice por los errores llega a jh sin el token ni la carpeta de jig.
func TestJigConAvanceElMotivoNoEnsenaElTokenNiLaCarpeta(t *testing.T) {
	p, _, _ := jigLento(t, `
echo "sesión eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJ4In0.firma no vale en $JIG_HOME" >&2
exit 1
`)
	t.Setenv("JIG_HOME", "/tmp/hogar-de-jig-de-prueba")
	_, err := p.jigConAvance("subiendo la historia", "--server", "https://jig.example.com", "git", "upload", ".", "--project", "x")
	if err == nil {
		t.Fatal("jig falló y jh no lo dice")
	}
	if m := err.Error(); strings.Contains(m, "eyJhbGci") || strings.Contains(m, "hogar-de-jig") || !strings.Contains(m, "[oculto]") {
		t.Errorf("motivo sin tapar o perdido: %q", m)
	}
}

// Lo que jh ya avisó antes de subir no se repite cuando jig lo dice; lo que jh no ve, pasa.
func TestJigConAvanceNoRepiteLoQueJhYaAviso(t *testing.T) {
	p, _, errores := jigLento(t, `
echo 'AVISO: los submódulos no se suben (ni su contenido ni a qué confirmación apuntan): lib' >&2
echo 'WARNING: of Git LFS files only the pointer arrives, not the content: a.bin' >&2
echo 'AVISO: se usa Git LFS; de lo que guarde en LFS llega solo el puntero, no el contenido: *.psd' >&2
echo '{"ok":true,"result":{"tx":3}}'
`)
	p.calla = arbolPunta{submodulos: []string{"lib"}, lfs: []string{"a.bin"}}.yaDicho()
	if _, err := p.jigConAvance("subiendo la historia", "--server", "https://jig.example.com", "git", "upload", ".", "--project", "x"); err != nil {
		t.Fatal(err)
	}
	dicho := errores.String()
	if strings.Contains(dicho, "submódulos") || strings.Contains(dicho, "WARNING") || !strings.Contains(dicho, "se usa Git LFS") {
		t.Fatalf("avisos de jig repetidos o perdidos:\n%s", dicho)
	}
}
