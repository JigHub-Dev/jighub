package deployments

// El «no» a un dato de un despliegue lleva colgado su campo (campoerr): la API lo pone en `error.details`.

import "jighub/internal/campoerr"

var (
	badTx     = campoerr.Dato{Field: "tx", Expected: "el número de un cambio del tronco principal que este entorno admita", Min: 1} // idioma: no (detalle del error para la API)
	badNote   = campoerr.Dato{Field: "note", Max: MaxText}
	badReason = campoerr.Dato{Field: "reason", Expected: "texto que no esté vacío", Max: MaxText} // idioma: no (detalle del error para la API)
	badAuto   = campoerr.Dato{Field: "auto_request", Allowed: []string{AutoVerified, AutoRelease, AutoPrevious}}
	badState  = campoerr.Dato{Field: "state", Allowed: []string{"en_curso", "correcto", "fallido", "cancelado"}}
	badLogURL = campoerr.Dato{Field: "log_url", Expected: "una dirección http o https, sin usuario ni contraseña", Max: MaxText} // idioma: no (detalle del error para la API)
)

// atField cuelga d de err sin cambiar su texto; nil sigue siendo nil.
func atField(err error, d campoerr.Dato) error { return campoerr.Con(err, d) }
