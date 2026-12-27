package jigd

import (
	"context"
	"errors"
	"log/slog"

	"jighub/internal/authz"
	"jighub/internal/textos"
)

// Plain dice, para quien usa la web, qué pasó y qué puede hacer cuando jig contesta un error o no contesta. El mensaje de jig
// habla de alcances, sockets y operaciones: va al registro del servidor, no a la pantalla. Las excepciones son la salida de la
// comprobación del proyecto y por qué no vale un jig.toml: lo que necesita quien escribió el cambio para arreglarlo.
func Plain(err error) string { return PlainIn(textos.EntregaAES(), err) }

// PlainIn es Plain en el idioma de ctx.
func PlainIn(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	slog.Warn("jig devolvió un error", "error", err) // idioma: no (registro)
	var own interface{ UserMessage() string }        // una negativa de jighub que ya viene escrita para la persona (tope.MemoryError)
	if errors.As(err, &own) {
		var said interface{ Mensaje(context.Context) string }
		if errors.As(err, &said) {
			return said.Mensaje(ctx)
		}
		return own.UserMessage()
	}
	if MaybeDone(err) {
		return textos.EntregaESeCorto.T(ctx)
	}
	if errors.Is(err, ErrUnavailable) {
		return textos.EntregaENoResponde.T(ctx)
	}
	var je *Error
	if !errors.As(err, &je) {
		return textos.EntregaEAlgoFallo.T(ctx)
	}
	if je.Limited {
		return textos.EntregaEDemasiadas.T(ctx)
	}
	if errors.Is(je, authz.ErrDiskFull) {
		return textos.OrgCDiscoLleno.T(ctx)
	}
	if IsDamaged(je) {
		return textos.EntregaEDanado.T(ctx)
	}
	switch je.Code {
	case "Forbidden", "Unauthorized":
		return textos.EntregaESinPermiso.T(ctx)
	case "Conflict":
		return textos.EntregaEConflicto.T(ctx)
	case CodeSecretHeld:
		return je.Message
	case CodeClobber:
		return textos.EntregaEBorrado.T(ctx)
	case "CheckFailed":
		return textos.EntregaEComprobacion.T(ctx) + je.Message
	case "Busy":
		return textos.EntregaEOcupado.T(ctx)
	case "BlockedPath":
		if je.Reason() == "scan" {
			return textos.EntregaEScan.T(ctx)
		}
		return textos.EntregaEArchivoClaves.T(ctx)
	case "CaseCollision":
		return textos.EntregaENombreNoVale.T(ctx)
	case "InvalidArgument":
		// De un jig.toml mal escrito jig da la línea y el motivo, que es lo que necesita quien lo escribió para arreglarlo.
		if d := je.details(); d.Reason == ReasonInvalidConfig {
			return textos.EntregaETomlNoVale.T(ctx) + d.Why
		}
		return textos.EntregaEDatosNoAceptados.T(ctx)
	case "NotFound", "Gone":
		return textos.EntregaEYaNoEsta.T(ctx)
	case "Closed":
		return textos.EntregaECerrado.T(ctx)
	case "TrunkLimit":
		return textos.EntregaETopePropuestas.T(ctx)
	case "QuotaExceeded":
		if TooManyProjects(err) {
			return textos.EntregaETopeProyectos.T(ctx)
		}
		if QueueFull(err) {
			return textos.EntregaEColaLlena.T(ctx)
		}
		return textos.EntregaESinEspacio.T(ctx)
	case "Unsupported", CodeOutdated:
		return textos.EntregaETodaviaNo.T(ctx)
	}
	return textos.EntregaEAlgoFallo.T(ctx)
}
