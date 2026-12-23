package web_test

import "testing"

func TestPunteroDeLFSSeDice(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"modelo.bin": []byte("version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 3145728\n"),
		"nota.txt":   []byte("el tamaño de un puntero: size 12\n"),
	})

	mustContain(t, "puntero", body(e.get(t, "/equipo/jig/archivo/modelo.bin")), "puntero de Git LFS", "3.0 MB", `href="/ayuda/traer-repositorio"`)
	mustNotContain(t, "texto normal", body(e.get(t, "/equipo/jig/archivo/nota.txt")), "puntero de Git LFS")
}
