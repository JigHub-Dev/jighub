package ajeno

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func registro(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	antes := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
	t.Cleanup(func() { slog.SetDefault(antes) })
	return &b
}

// Un pánico se queda en ErrNoAnalizado y en el registro no sale lo que llevaba dentro.
func TestAnalizarParaUnPanicoSinVolcarElContenido(t *testing.T) {
	log := registro(t)
	v, err := Analizar(context.Background(), "prueba", 1, 10, time.Second, func() (int, error) { panic("contenido-privado") })
	if v != 0 || !errors.Is(err, ErrNoAnalizado) {
		t.Fatalf("v=%d err=%v", v, err)
	}
	if strings.Contains(log.String(), "contenido-privado") || !strings.Contains(log.String(), "analizador=prueba") {
		t.Fatalf("registro: %s", log)
	}
}

func TestAnalizarParaUnFalloDelPropioGo(t *testing.T) {
	registro(t)
	_, err := Analizar(context.Background(), "prueba", 0, 0, time.Second, func() (byte, error) {
		var b []byte
		return b[len(b)], nil
	})
	if !errors.Is(err, ErrNoAnalizado) {
		t.Fatal(err)
	}
}

func TestAnalizarNoEmpiezaPasadoElTope(t *testing.T) {
	registro(t)
	_, err := Analizar(context.Background(), "prueba", 11, 10, time.Second, func() (int, error) {
		t.Error("no tenía que correr")
		return 0, nil
	})
	if !errors.Is(err, ErrNoAnalizado) {
		t.Fatal(err)
	}
}

func TestAnalizarDejaDeEsperarAlPlazo(t *testing.T) {
	registro(t)
	suelta := make(chan struct{})
	defer close(suelta)
	_, err := Analizar(context.Background(), "prueba-plazo", 0, 0, 20*time.Millisecond, func() (int, error) { <-suelta; return 1, nil })
	if !errors.Is(err, ErrNoAnalizado) {
		t.Fatal(err)
	}
}

// Quien se va no cuenta como fallo del análisis.
func TestAnalizarConQuienPideYaIdo(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Analizar(ctx, "prueba", 0, 0, time.Second, func() (int, error) { return 1, nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Red deja el resultado como diga falla y el que llama sigue.
func TestRed(t *testing.T) {
	registro(t)
	f := func() (n int, err error) {
		defer Red("prueba", func(e error) { n, err = -1, e })
		n = 5
		panic(errors.New("x"))
	}
	if n, err := f(); n != -1 || !errors.Is(err, ErrNoAnalizado) {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
