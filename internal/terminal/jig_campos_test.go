package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func respondeJig(salida string) error {
	p := &peticion{ctx: context.Background(), e: &Entorno{Jig: func(context.Context, string, ...string) ([]byte, error) { return []byte(salida), errors.New("exit 1") }}}
	_, err := p.jigEn("", "push")
	return err
}

// jh entiende el «no» de jig por su campo, con la frase en cualquier idioma, y el de la 313 por la frase.
func TestMotivosDeJigPorCampoYPorFraseDeLa313(t *testing.T) {
	for salida, want := range map[string]string{
		`{"ok":false,"error":{"code":"InvalidArgument","message":"x","details":{"reason":"rehearsal_unread"}}}`: jigSinLeer,
		`{"ok":false,"error":{"message":"jig push: pide haber leído el ensayo"}}`:                               jigSinLeer,
		`{"ok":false,"error":{"code":"InvalidArgument","message":"x","details":{"reason":"unknown_command"}}}`:  jigNoSabe,
		`{"ok":false,"error":{"message":"la rama main de x no es un espejo de este proyecto"}}`:                 jigNoEsEspejo,
		`{"ok":false,"error":{"message":"otra cosa"}}`:                                                          "",
	} {
		if got := motivoDeJig(respondeJig(salida)); got != want {
			t.Errorf("%s: %q", salida, got)
		}
	}
	for salida, want := range map[string]bool{
		`{"ok":false,"error":{"code":"NotFound","message":"x"}}`:                                                           true,
		`{"ok":false,"error":{"code":"Forbidden","message":"x","details":{"reason":"access","cause":"scope"}}}`:            true,
		`{"ok":false,"error":{"code":"Forbidden","message":"x","details":{"reason":"access","cause":"unauthenticated"}}}`:  false,
		`{"ok":false,"error":{"code":"Forbidden","message":"no existe el proyecto p en h","details":{"reason":"access"}}}`: true,
		`{"ok":false,"error":{"code":"Forbidden","message":"la sesión caducó o se revocó","details":{"reason":"access"}}}`: false,
	} {
		if got := sinProyecto(respondeJig(salida)); got != want {
			t.Errorf("%s: %v", salida, got)
		}
	}
}

// La 313 no conoce JIG_LANG; el jig siguiente, sin ella, hablaría el idioma de la máquina.
func TestElJigDeJhHablaElIdiomaDeJh(t *testing.T) {
	bin := t.TempDir()
	guion(t, filepath.Join(bin, "jig"), "printf %s \"$JIG_LANG\"")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("JIG_LANG", "en")
	if out, err := ejecutarJig(context.Background(), func(string) string { return "" }, bin); err != nil || string(out) != "es" {
		t.Errorf("%q %v", out, err)
	}
}

func TestLoQueNoSaleVieneDelEnsayo(t *testing.T) {
	err := respondeJig(`{"ok":false,"result":{"tip_blocked":true,"tip_review":[{"path":"a/b","fate":"omitted","class":"token"},{"path":"c","fate":"unclassified","class":null}]}}`)
	if got := loQueNoSale(err, ""); !slices.Equal(got, []string{"No puede salir:", "  omisión (token): a/b", "  sin clasificar: c"}) {
		t.Errorf("%q", got)
	}
}

func TestVersionDeJigComoDatos(t *testing.T) {
	nueva := `{"name":"jig","version":"0.1.0","trunk_tx":664,"built_from":664,"server":{"version":"0.1.0","built_from":"313"}}`
	if a, b := versionDicha(nueva), versionEnMarcha(nueva); !slices.Equal(a, []uint64{664, 0}) || !slices.Equal(b, []uint64{313, 0}) {
		t.Errorf("%v %v", a, b)
	}
	if got := versionDicha(`{"built_from":313,"server":null,"version":"0.1.0"}`); !slices.Equal(got, []uint64{313, 0}) {
		t.Errorf("la de la 313: %v", got)
	}
	if versionDicha("jigd 0.1.0 (tronco @313)\n") != nil || versionEnMarcha(`{"server":null}`) != nil {
		t.Error("sin el dato no hay versión")
	}
}
