package web

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Por qué jig metió un cambio sin correr el `check` (`check_skipped` al entrar, desde jig @234). Un jig anterior no lo manda y
// queda el aviso de siempre.
//
// Cada motivo lleva sus dos textos: el aviso de una vez al entrar y el de la página del cambio, que cuenta lo que pasó
// entonces y sigue siendo cierto aunque después lo pruebe un runner.
var sinCheckTexts = map[string]struct{ aviso, ficha string }{
	"host_only": {
		aviso: "El cambio entró sin comprobación previa: el servidor de esta instalación no ejecuta código. Solo lo puede probar un runner.",
		ficha: "Sin comprobación previa: el servidor de esta instalación no ejecuta código.",
	},
	"server_exec_off": {
		aviso: "El cambio entró sin comprobación previa: la ejecución en el servidor está apagada para este proyecto. Solo lo puede probar un runner.",
		ficha: "Sin comprobación previa: la ejecución en el servidor estaba apagada para este proyecto.",
	},
	"no_check_declared": {
		aviso: "El cambio entró sin comprobación previa: el proyecto no declara ningún check en su jig.toml.",
		ficha: "Sin comprobación previa: el proyecto no declaraba ningún check en su jig.toml.",
	},
}

// No son «ok», porque nada se comprobó; van en warnedOK porque el cambio sí entró.
func init() {
	for why, text := range sinCheckTexts {
		flashTexts["sin-check-"+why] = [2]string{"info", text.aviso}
		warnedOK["sin-check-"+why] = true
	}
}

// sinCheckDeCambio es el motivo guardado de un @N de principal; vacío si no consta. Si el tronco vuelve atrás, jig repite
// números: solo vale lo apuntado cerca de la hora de la ficha.
func (s *Server) sinCheckDeCambio(ctx context.Context, project uuid.UUID, rec jigd.Record) string {
	if jigd.TrunkOf(ctx) != "" {
		return ""
	}
	margen := time.Hour.Milliseconds()
	why, err := s.q.GetCheckSkip(ctx, store.GetCheckSkipParams{ProjectID: project, Tx: int64(rec.Tx), DesdeMs: rec.TimeUnixMs - margen, HastaMs: rec.TimeUnixMs + margen})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("no se pudo leer por qué entró sin comprobación", "tx", rec.Tx, "error", err)
		}
		return ""
	}
	return sinCheckTexts[why].ficha
}

// flashAlEntrar es el aviso de un cambio que entró: el de siempre o, si jig dice por qué no lo comprobó, ese motivo.
func flashAlEntrar(normal, sinCheck string) string {
	if _, ok := sinCheckTexts[sinCheck]; ok {
		return "sin-check-" + sinCheck
	}
	return normal
}
