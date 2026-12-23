package api

import (
	"errors"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/proposals"
	"jighub/internal/releases"
	"jighub/internal/webhooks"
)

// Lo que una versión escribe al vuelo trae el campo colgado y sigue siendo un error de usuario.
func TestElNoDeUnaVersionTraeSuCampo(t *testing.T) {
	err := campoerr.Con(&releases.Error{Msg: "El título admite hasta 200 caracteres."}, campoerr.Dato{Field: "title", Max: 200})
	if d, ok := fieldOf(err); !ok || d.Field != "title" || !releases.IsUserError(err) {
		t.Errorf("%+v %v %v", d, ok, releases.IsUserError(err))
	}
}

// La comunidad escribe sus textos al vuelo: el campo colgado no le quita ser un mensaje para la persona.
func TestElCampoNoCambiaUnErrorDeComunidad(t *testing.T) {
	err := campoerr.Con(community.ErrBadInput, campoerr.Dato{Field: "title", Min: 3, Max: 200})
	if d, ok := fieldOf(err); !ok || d.Field != "title" || !community.IsUser(err) {
		t.Errorf("%+v %v %v", d, ok, community.IsUser(err))
	}
}

// Una propuesta que no vale sigue siendo un error de usuario y dice el campo.
func TestElNoDeUnaPropuestaTraeSuCampo(t *testing.T) {
	err := campoerr.Con(&proposals.Error{Msg: "El título admite hasta 200 caracteres."}, campoerr.Dato{Field: "title", Max: proposals.MaxTitle})
	if d, ok := fieldOf(err); !ok || d.Field != "title" || !proposals.IsUserError(err) {
		t.Errorf("%+v %v %v", d, ok, proposals.IsUserError(err))
	}
}

// Un error de cuentas con campo colgado sigue siendo de cuentas.
func TestElNoDeUnProyectoTraeSuCampo(t *testing.T) {
	err := campoerr.Con(&accounts.Error{Kind: accounts.KindInvalid, Msg: "La visibilidad es private, internal o public."}, campoerr.Dato{Field: "visibility"})
	var ae *accounts.Error
	if d, ok := fieldOf(err); !ok || d.Field != "visibility" || !errors.As(err, &ae) || accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("%+v %v", d, ok)
	}
}

// Cada «no» de un webhook dice su campo.
func TestElNoDeUnWebhookDiceElCampo(t *testing.T) {
	for _, c := range []struct {
		err   error
		campo string
	}{
		{webhooks.ErrName, "name"},
		{webhooks.ErrFormat, "format"},
		{webhooks.ErrTelegramChat, "chat_id"},
	} {
		if d, ok := fieldOf(c.err); !ok || d.Field != c.campo {
			t.Errorf("%v: %+v %v, quería %s", c.err, d, ok, c.campo)
		}
	}
}
