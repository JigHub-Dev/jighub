package onboarding

import (
	"errors"
	"testing"

	"jighub/internal/jigd"
)

// Lo que jigd no admite pausa el espejo; reintentarlo no cambia nada. Si además dice que la confirmación no entró, manda eso.
func TestPushFailureLoQueJigNoAdmite(t *testing.T) {
	for _, c := range []struct{ message, code string }{
		{"este servidor no guarda copias de trabajo: usa jig clone y trabaja en tu máquina", PauseUnsupported},
		{"la confirmación abc123 no entró: este servidor no ejecuta comandos del proyecto", PauseRefused},
	} {
		var f *Failure
		if err := pushFailure(&jigd.Error{Op: "git_push", Code: "Unsupported", Message: c.message}); !errors.As(err, &f) || !f.Permanent || f.Code != c.code {
			t.Errorf("%q: %+v", c.message, f)
		}
	}
}

// Un `Busy` de jig no es un rechazo, aunque su mensaje hable del tronco o de una confirmación que no entró: se reintenta.
func TestPushFailureBusyNoPausa(t *testing.T) {
	for _, message := range []string{
		"la confirmación abc123 no entró: el tronco avanzó demasiado rápido para confirmar el cambio; vuelve a intentar jig land",
		"la confirmación abc123 no entró: el lote cambió mientras tanto; vuelve a intentar jig land (las 2 anteriores sí entraron)",
		"jigd tiene demasiadas conexiones abiertas; reintenta en unos segundos",
	} {
		var f *Failure
		if err := pushFailure(&jigd.Error{Op: "git_push", Code: "Busy", Message: message}); !errors.As(err, &f) || f.Permanent || f.Code != CodeJigd {
			t.Errorf("%q: %+v", message, f)
		}
	}
}

// El token de `git_push` caduca a mitad o el emisor se niega: ni una cosa ni la otra pausa el espejo.
func TestPushFailureTokenNoPausa(t *testing.T) {
	for _, e := range []*jigd.Error{
		{Op: "git_push", Code: "Unauthenticated", Message: "la confirmación abc123 no entró: el token dejó de valer antes de aplicar el cambio"},
		{Op: "token", Code: "Forbidden", Message: "jighub solo trae lo de un espejo activo"},
	} {
		var f *Failure
		if err := pushFailure(e); !errors.As(err, &f) || f.Permanent || f.Code != CodeJigd {
			t.Errorf("%q: %+v", e.Message, f)
		}
	}
}
