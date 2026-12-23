package trunks

// El «no» a un dato de un tronco o de un marcador lleva colgado su campo (campoerr): la API lo pone en `error.details`.

import (
	"errors"

	"jighub/internal/campoerr"
)

var (
	badName        = campoerr.Dato{Field: "name", Expected: "minúsculas, números y . _ / -, empezando por letra o número; ni solo números ni «principal»", Max: 64}
	badNameTaken   = campoerr.Dato{Field: "name", Expected: "un nombre que no se haya usado, aunque su tronco esté cerrado"}
	badPurpose     = campoerr.Dato{Field: "purpose", Min: 3, Max: 300}
	badOrigin      = campoerr.Dato{Field: "origin", Expected: "vacío, N, @N o tronco@N (también tronco@verde), con un cambio que exista"}
	badCloseName   = campoerr.Dato{Field: "name", Expected: "un tronco abierto que no sea «principal»"}
	badCloseReason = campoerr.Dato{Field: "reason", Max: 200}
	badPerOwner    = campoerr.Dato{Field: "per_owner", Min: 1, Max: 64}
	badPrincipal   = campoerr.Dato{Field: "principal_purpose", Max: 300}
	badPatterns    = campoerr.Dato{Field: "patterns", Expected: "patrones que empiecen con letra o *, con minúsculas, números, . _ - y * (64 caracteres como mucho)", Max: MaxProtected}

	badMarkerName   = campoerr.Dato{Field: "name", Expected: "empieza con letra y usa minúsculas, números y . _ -; no es verde, verde-completo ni punta", Max: 64}
	badMarkerTaken  = campoerr.Dato{Field: "name", Expected: "un nombre de marcador que no se haya usado"}
	badMarkerKind   = campoerr.Dato{Field: "kind", Allowed: []string{"fixed", "moving"}}
	badMarkerTx     = campoerr.Dato{Field: "tx", Expected: "el número de un cambio", Min: 1}
	badMarkerReason = campoerr.Dato{Field: "reason", Expected: "texto que no esté vacío"}
)

// bad es un *Error con su texto de un dato que no vale: d dice cuál y qué se admite.
func bad(d campoerr.Dato, msg string) error { return campoerr.Con(&Error{Msg: msg}, d) }

// taken cuelga d de err si jig dijo que el nombre ya se usó.
func taken(err error, d campoerr.Dato) error {
	var e *Error
	if errors.As(err, &e) && e.Code == "Conflict" {
		return campoerr.Con(err, d)
	}
	return err
}
