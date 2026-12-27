package idioma

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestQuienDecideElIdioma(t *testing.T) {
	for _, c := range []struct {
		cookie, accept string
		quiere         Lengua
	}{
		{"", "", EN},
		{"", "es-CO,es;q=0.9,en;q=0.8", ES},
		{"", "en-US,en;q=0.9,es;q=0.8", EN},
		{"", "fr-FR,fr;q=0.9", EN},
		{"", "fr;q=1, es;q=0.4, en;q=0.2", ES},
		{"", "en;q=0, es", ES},
		{"es", "en-US", ES},
		{"en", "es-ES", EN},
		{"xx", "es", ES},
	} {
		if l := DelNavegador(c.cookie, c.accept); l != c.quiere {
			t.Errorf("cookie %q, accept %q: %s, quería %s", c.cookie, c.accept, l, c.quiere)
		}
	}
	ctx := ConPeticion(context.Background(), ES)
	DeLaCuenta(ctx, "")
	if Actual(ctx) != ES {
		t.Error("una cuenta que no eligió no cambia lo que pide el navegador")
	}
	DeLaCuenta(context.WithoutCancel(ctx), "en")
	if Actual(ctx) != EN {
		t.Error("lo elegido en la cuenta manda sobre el navegador")
	}
}

func TestTextosYFormatos(t *testing.T) {
	en, es := Con(context.Background(), "en"), Con(context.Background(), "es")
	saludo := Nuevo2[string, int]("%s has %d", "%[2]d tiene %[1]s")
	if saludo.T(en, "Ana", 2) != "Ana has 2" || saludo.T(es, "Ana", 2) != "2 tiene Ana" {
		t.Error(saludo.T(en, "Ana", 2), "/", saludo.T(es, "Ana", 2))
	}
	p := NuevoPlural("%s file", "%s files", "Un archivo", "%s archivos")
	for ctx, quiere := range map[context.Context][3]string{en: {"1 file", "0 files", "12,000 files"}, es: {"Un archivo", "0 archivos", "12.000 archivos"}} {
		if got := [3]string{p.T(ctx, 1), p.T(ctx, 0), p.T(ctx, 12000)}; got != quiere {
			t.Errorf("%q, quería %q", got, quiere)
		}
	}
	if Numero(es, -1234) != "-1234" || Numero(en, -1234567) != "-1,234,567" {
		t.Error(Numero(es, -1234), Numero(en, -1234567))
	}
	d := time.Date(2026, 12, 1, 9, 5, 0, 0, time.UTC)
	if DiaHora(en, d) != "Dec 1, 2026, 09:05" || DiaHora(es, d) != "1 dic 2026, 09:05" {
		t.Error(DiaHora(en, d), "/", DiaHora(es, d))
	}
	if Tamano(en, 1536) != "1.5 KB" || Tamano(es, 1536) != "1,5 KB" {
		t.Error(Tamano(en, 1536), Tamano(es, 1536))
	}
}

func TestFallosDeUnCatalogo(t *testing.T) {
	for _, d := range []declarado{
		{0, "Save", ""}, {0, "Save %s", "Guardar"}, {1, "Page %d", "Página"}, {1, "Page %d", "Página %s"},
		{2, "%s and %s", "%[1]s y %[1]s"}, {1, "%s %s", "%s %s"}, {enPlural, "%d files", "%s archivos"},
	} {
		if revisar(d) == "" {
			t.Errorf("%+v debería fallar", d)
		}
	}
	for _, d := range []declarado{{0, "100% done", "100 % hecho"}, {1, "%d%% done", "%d %% hecho"}, {enPlural, "A file", "%s archivos"}} {
		if f := revisar(d); f != "" {
			t.Errorf("%+v: %s", d, f)
		}
	}
}

func TestMensajeDeUnError(t *testing.T) {
	en := Con(context.Background(), "en")
	falta := NuevoError(Nuevo("You need an account", "Hace falta una cuenta"))
	envuelto := fmt.Errorf("guardar: %w", falta)
	if Mensaje(en, envuelto) != "You need an account" || falta.Error() != "Hace falta una cuenta" || !errors.Is(envuelto, falta) {
		t.Error(Mensaje(en, envuelto), "/", falta.Error())
	}
	if Mensaje(en, errors.New("sin traducir")) != "sin traducir" {
		t.Error("un error sin traducción se enseña como está")
	}
}

type errorConCupo struct {
	n     int
	causa error
}

func (e errorConCupo) Error() string { return fmt.Sprintf("caben %d", e.n) }
func (e errorConCupo) Unwrap() error { return e.causa }
func (e errorConCupo) Mensaje(ctx context.Context) string {
	return Nuevo1[int]("%d fit", "caben %d").T(ctx, e.n)
}

func TestMensajeDeUnErrorConDatos(t *testing.T) {
	en := Con(context.Background(), "en")
	err := fmt.Errorf("subir: %w", errorConCupo{3, NuevoError(Nuevo("It is full", "Está lleno"))})
	if got := Mensaje(en, err); got != "3 fit" {
		t.Error(got)
	}
}
