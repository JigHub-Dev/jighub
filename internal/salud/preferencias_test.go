package salud

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCadaComprobacionAvisaDondeSeElige(t *testing.T) {
	ctx := context.Background()
	v, mail, now := nuevaVigia(t)
	v.Disco = func() (int, error) { return diskFullAt, nil }
	var hooks []string
	v.Webhook = func(_ context.Context, key, _, _ string) error {
		hooks = append(hooks, key)
		return nil
	}
	change := func(c Cambio) {
		t.Helper()
		if _, err := v.CambiarAviso(ctx, Disco, c, nil); err != nil {
			t.Fatal(err)
		}
	}

	hours := 2
	change(Cambio{Horas: &hours})
	revisar(t, v, mail, now, 0, 0)
	if len(hooks) != 0 {
		t.Fatalf("silenciada: %v", hooks)
	}
	// Al acabar el silencio sigue mal: avisa entonces, sin esperar una semana.
	revisar(t, v, mail, now, 3*time.Hour, 1)
	if len(hooks) != 1 {
		t.Fatalf("tras el silencio: %v", hooks)
	}

	off := false
	change(Cambio{Correo: &off, Horas: &hours})
	revisar(t, v, mail, now, 3*time.Hour, 1)
	if len(hooks) != 2 {
		t.Fatalf("solo por webhook: %v", hooks)
	}

	if _, err := v.CambiarAviso(ctx, Disco, Cambio{Para: &[]string{"nadie"}}, nil); err == nil {
		t.Fatal("solo puede elegirse a quien administra")
	}
	if _, err := v.CambiarAviso(ctx, "no-hay", Cambio{Correo: &off}, nil); !errors.Is(err, ErrComprobacion) {
		t.Fatalf("clave desconocida: %v", err)
	}
	if err := v.QuitarAviso(ctx, Disco); err != nil {
		t.Fatal(err)
	}
	list, err := v.Avisos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if !a.Correo || !a.Webhook || a.Hasta != nil || len(a.Para) != 0 {
			t.Fatalf("de fábrica: %+v", a)
		}
	}
}
