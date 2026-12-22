package pintor

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type medias struct{ N int64 }

func (medias) Degraded() bool { return true }

func init() {
	Register("prueba.medias", func([]byte, string) (medias, error) { return medias{time.Now().UnixNano()}, nil })
	Register("prueba.eco", func(src []byte, _ string) (string, error) { return string(src), nil })
	Register("prueba.memoria", func([]byte, string) (string, error) {
		var keep [][]byte
		for range 1024 {
			b := make([]byte, 4<<20)
			for i := 0; i < len(b); i += 4096 {
				b[i] = 1
			}
			keep = append(keep, b)
			time.Sleep(time.Millisecond)
		}
		return string(keep[0][:1]), nil
	})
	Register("prueba.tope", func(_ []byte, opts string) (string, error) {
		if opts == "primera" {
			return "", ErrNotPainted
		}
		return "pintado", nil
	})
	Register("prueba.cpu", func([]byte, string) (string, error) {
		for {
		}
	})
}

// El binario de pruebas hace de pintor cuando lo lanza el grupo.
func TestMain(m *testing.M) {
	if os.Getenv(EnvChild) != "" {
		if err := Serve(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPool(t *testing.T) {
	p := Start(os.Args[0])
	Install(p)
	defer func() { Install(nil); p.Close() }()
	paint := func(op, src string) (string, error) {
		return Do(context.Background(), op, []byte(src), "", func() (string, error) { return "local", nil })
	}
	if out, err := paint("prueba.eco", "hola"); err != nil || out != "hola" {
		t.Fatalf("eco: %q %v", out, err)
	}
	for _, op := range []string{"prueba.memoria", "prueba.cpu"} {
		start := time.Now()
		if _, err := paint(op, "x"); !errors.Is(err, ErrNotPainted) {
			t.Fatalf("%s: %v", op, err)
		}
		if d := time.Since(start); d > 6*time.Second {
			t.Fatalf("%s tardó %v", op, d)
		}
		start = time.Now()
		if _, err := paint(op, "x"); !errors.Is(err, ErrNotPainted) || time.Since(start) > 100*time.Millisecond {
			t.Fatalf("%s: no quedó en la caché (%v)", op, err)
		}
		// El mismo texto con otras opciones (otro @N en las direcciones) tampoco se vuelve a intentar.
		start = time.Now()
		_, err := Do(context.Background(), op, []byte("x"), "otras", func() (string, error) { return "local", nil })
		if !errors.Is(err, ErrNotPainted) || time.Since(start) > 100*time.Millisecond {
			t.Fatalf("%s con otras opciones: se volvió a pintar (%v)", op, err)
		}
	}
	// Lo que salió a medias no se recuerda.
	half := func() int64 {
		r, err := Do(context.Background(), "prueba.medias", []byte("x"), "", func() (medias, error) { return medias{}, nil })
		if err != nil {
			t.Fatal(err)
		}
		return r.N
	}
	if a, b := half(), half(); a == b {
		t.Fatalf("quedó en la caché: %d", a)
	}
	// Después de dos muertes el grupo sigue pintando.
	if out, err := paint("prueba.eco", "otra"); err != nil || out != "otra" {
		t.Fatalf("eco después: %q %v", out, err)
	}
}

// Solo los paquetes que pintan a través del pintor importan un motor de markdown o de resaltado.
func TestNadiePintaPorSuCuenta(t *testing.T) {
	// codesearch solo usa de chroma los nombres de los lenguajes.
	allowed := map[string]bool{"internal/md": true, "internal/highlight": true, "internal/gallery": true, "internal/codesearch": true}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, filepath.Dir(path))
			rel = filepath.ToSlash(rel)
			if allowed[rel] || strings.HasPrefix(rel, "internal/md/") {
				return nil
			}
			for _, motor := range []string{`"github.com/yuin/goldmark"`, `"github.com/yuin/goldmark/renderer`, `"github.com/alecthomas/chroma`} {
				if strings.Contains(string(b), motor) {
					t.Errorf("%s importa %s: lo que pinta texto ajeno va por internal/md, highlight o gallery, que usan el pintor", path, motor)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Lo que una operación dice que pasa de sus topes se recuerda por el texto, sin las opciones: no se vuelve a intentar.
func TestTopeSeRecuerda(t *testing.T) {
	p := Start(os.Args[0])
	Install(p)
	defer func() { Install(nil); p.Close() }()
	for _, opts := range []string{"primera", "otra"} {
		_, err := Do(context.Background(), "prueba.tope", []byte("x"), opts, func() (string, error) { return "local", nil })
		if !errors.Is(err, ErrNotPainted) {
			t.Fatalf("%s: %v", opts, err)
		}
	}
}
