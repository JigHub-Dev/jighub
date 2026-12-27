package jigd_test

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// entrar mete un archivo con un `land` de una línea.
func entrar(ctx context.Context, c *jigd.Client, project, name string) error {
	return c.Call(ctx, "land", map[string]any{"project": project, "base": "@1", "agent": "prueba", "motive": name,
		"files": []map[string]any{{"path": name + ".txt", "content": name + "\n"}}}, nil)
}

// veces cuenta cuántas veces está cada motivo en el tronco.
func veces(t *testing.T, c *jigd.Client, project string) map[string]int {
	t.Helper()
	lg, err := c.Log(context.Background(), project, 0, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := map[string]int{}
	for _, r := range lg.Records {
		n[r.Motive]++
	}
	return n
}

// jigd se cae a mitad de una entrada y vuelve: la llamada acaba bien y el cambio está una vez, ni perdido ni repetido.
func TestRealCaidaAMitadDeUnLand(t *testing.T) {
	jd := jigdtest.Start(t)
	project := jd.NewProject(map[string]string{"a.txt": "a\n"})
	c := jigd.New(jd.Socket)
	c.WaitFor(20 * time.Second)
	const caidas = 12
	var entradas []string
	for i := range caidas {
		hecho := make(chan error, 1)
		parar := make(chan struct{})
		lote := make(chan string, 10_000)
		go func() {
			for j := 0; ; j++ {
				select {
				case <-parar:
					hecho <- nil
					return
				default:
				}
				name := fmt.Sprintf("c%d-%d", i, j)
				if err := entrar(context.Background(), c, project, name); err != nil {
					hecho <- fmt.Errorf("%s: %w", name, err)
					return
				}
				lote <- name
			}
		}()
		time.Sleep(time.Duration(40+i*7) * time.Millisecond) // cada caída, en otro punto
		jd.Stop(os.Kill)
		jd.Restart()
		close(parar)
		if err := <-hecho; err != nil {
			t.Fatal(err)
		}
		close(lote)
		for name := range lote {
			entradas = append(entradas, name)
		}
	}
	n := veces(t, c, project)
	for _, name := range entradas {
		if n[name] != 1 {
			t.Errorf("%s está %d veces", name, n[name])
		}
	}
	if len(entradas) < caidas {
		t.Errorf("solo %d entradas con %d caídas", len(entradas), caidas)
	}
}

// Mientras jigd se para, contesta que se está parando y no hace nada: también lo que no se puede repetir a ciegas espera a que
// vuelva y sale bien, sin dudas de si se hizo.
func TestRealParadaOrdenada(t *testing.T) {
	jd := jigdtest.Start(t)
	project := jd.NewProject(map[string]string{"a.txt": "a\n"})
	c := jigd.New(jd.Socket)
	c.WaitFor(20 * time.Second)
	parado := make(chan struct{})
	go func() { jd.Stop(syscall.SIGTERM); close(parado) }()
	for { // hasta que lo diga: una sonda sigue contestando, una lectura no
		if _, err := jd.Request("log", map[string]any{"project": project}); err != nil {
			break
		}
	}
	hecho := make(chan error, 1)
	go func() {
		hecho <- c.MarkCreate(context.Background(), project, "v1", "fixed", 1, "la primera", "prueba")
	}()
	<-parado
	jd.Restart()
	if err := <-hecho; err != nil {
		t.Fatalf("%v (quizá hecho: %v)", err, jigd.MaybeDone(err))
	}
	if m, err := c.Markers(context.Background(), project); err != nil || len(m.Markers) != 1 {
		t.Fatalf("%+v %v", m, err)
	}
}
