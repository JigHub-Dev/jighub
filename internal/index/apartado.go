package index

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Un @N cuyos datos la base no admite se aparta para que no pare a los siguientes: queda en el registro y apuntado para quien
// administra la instalación (internal/salud).

// PrefijoApartado es el de las filas de instance_settings de lo apartado: una por proyecto y @N.
const PrefijoApartado = "indice_apartado:"

// SetAside dice si err es de los datos de ese @N, y no de la base o de la red, y en ese caso lo apunta: quien llama sigue con el
// siguiente.
func SetAside(ctx context.Context, q store.Querier, project store.Project, tx uint64, err error) bool {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || !dataError(pe.Code) {
		return false
	}
	slog.ErrorContext(ctx, "índice: un cambio apartado porque sus datos no se pueden guardar",
		"proyecto", project.Slug, "tx", tx, "error", err)
	key := PrefijoApartado + project.ID.String() + ":" + strconv.FormatUint(tx, 10)
	if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: key, Value: pe.Code}); err != nil {
		slog.ErrorContext(ctx, "índice: no se pudo apuntar el cambio apartado", "proyecto", project.Slug, "tx", tx, "error", err)
	}
	return true
}

// noteSetAside guarda lo que de un cambio apartado cuenta para los topes de su agente: el registro del tronco no lo tiene.
func noteSetAside(ctx context.Context, q store.Querier, project store.Project, r jigd.Record) {
	if r.IndexKind() != "land" {
		return
	}
	agent := r.Agent
	if len(agent) > 1000 {
		agent = strings.ToValidUTF8(agent[:1000], "")
	}
	err := q.AddUnindexedLand(ctx, store.AddUnindexedLandParams{ProjectID: project.ID, Tx: int64(r.Tx), Agent: agent,
		Files: int32(min(max(r.Files, 0), 1<<30)), LandedAt: pgtype.Timestamptz{Time: time.UnixMilli(r.TimeUnixMs), Valid: true}})
	if err != nil {
		slog.ErrorContext(ctx, "índice: un cambio apartado no se pudo apuntar para los topes", "proyecto", project.Slug, "tx", r.Tx, "error", err)
	}
}

// dataError son los códigos de PostgreSQL que dependen de la fila: datos (22), límites (54), NOT NULL y CHECK.
func dataError(code string) bool {
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "54") || code == "23502" || code == "23514"
}
