// Package reservas aparta en la organización destino el nombre y la plaza de cuota de un proyecto antes de pedirle a jig que lo
// escriba (crear y derivar). Primero la base y después jig: jig no tiene borrado de proyectos, así que un alta que la base va a
// rechazar (seguridad por filas, cuota, nombre) tiene que rechazarse antes de que exista nada en jig.
//
// El ciclo es Take (antes de jig), Claim (en la transacción que inserta el proyecto) y, si algo falla, Release cuando jig
// seguro que no escribió nada o Abandon cuando pudo escribirlo. Una reserva vencida o abandonada no cuenta en la cuota ni
// bloquea el nombre; quien vuelve a pedirlo desde el mismo origen la recibe marcada como Orphan y puede registrar lo que jig
// ya tiene sin copiarlo otra vez.
//
// Todo corre con el contexto de la organización destino (internal/rls). La única excepción es leer, antes de apartar, si
// alguna organización ya registró el nombre de jig: sin eso, quien lo vuelve a escribir en jig quedaría enseñado en la fila ajena.
package reservas

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/nombres"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// TTL es cuánto vale una reserva: bastante más que el plazo más largo de una escritura en jig (una copia, 5 minutos).
const TTL = 30 * time.Minute

// cleanupTimeout es el plazo para soltar una reserva cuando la petición que la tomó ya no está.
const cleanupTimeout = 10 * time.Second

// ErrTaken: el nombre ya lo usa (o lo está creando) otro proyecto de la organización o de jig.
var ErrTaken = errors.New("ese nombre ya está en uso")

// Request es lo que se quiere apartar.
type Request struct {
	Org         uuid.UUID
	Slug        string
	JigdProject string
	By          uuid.UUID  // quién lo pide; uuid.Nil si no hay cuenta
	Origin      *uuid.UUID // el proyecto del que se deriva; nil al crear
}

// Reservation es lo apartado.
type Reservation struct {
	ID  uuid.UUID
	Org uuid.UUID
	// Orphan: sustituye a una reserva vencida del mismo nombre y origen, o sea, un intento que se quedó a medias: jig puede
	// tener ya el proyecto.
	Orphan bool
	// other: la marca de un intento a medias de otro origen, con el mismo nombre, que esta reserva sustituyó.
	other *store.CreateReservationParams
}

// Take comprueba cuota y nombre libre en la organización destino y la aparta. Devuelve *quota.Exceeded o ErrTaken si no cabe.
// q puede ser nil (nada se limita).
func Take(ctx context.Context, pool *pgxpool.Pool, q *quota.Service, r Request) (Reservation, error) {
	out := Reservation{Org: r.Org}
	// Antes de abrir la transacción: no pide una segunda conexión del pool con la primera ocupada.
	used, err := store.New(pool).JigdNameRegistered(rls.Maintenance(ctx, "reservas: el nombre de jig que registró cualquier organización"), r.JigdProject)
	if err != nil {
		return out, err
	}
	if used {
		return out, ErrTaken
	}
	ctx = rls.WithOrg(ctx, r.Org)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qs := store.New(tx)
	// El cerrojo de la organización antes que las filas de reserva: quien consume una (Claim) ya lo trae tomado.
	if _, err := qs.LockOrgForQuota(ctx, r.Org); err != nil {
		return out, err
	}
	stale, err := qs.DeleteStaleReservations(ctx, store.DeleteStaleReservationsParams{OrgID: r.Org, Slug: r.Slug, JigdProject: r.JigdProject})
	if err != nil {
		return out, err
	}
	for _, s := range stale {
		if s.OrgID != r.Org || !nombres.SameProject(s.Slug, r.Slug) || s.JigdProject != r.JigdProject {
			continue
		}
		if same(s.OriginProjectID, r.Origin) {
			out.Orphan = true
		} else { // sin ttl: nace vencida
			out.other = &store.CreateReservationParams{OrgID: r.Org, Slug: r.Slug, JigdProject: r.JigdProject, OriginProjectID: s.OriginProjectID}
		}
	}
	if err := q.Check(ctx, qs, r.Org, quota.Projects, 1); err != nil {
		return out, err
	}
	taken, err := qs.ProjectSlotTaken(ctx, store.ProjectSlotTakenParams{OrgID: r.Org, Slug: r.Slug, JigdProject: r.JigdProject})
	if err != nil {
		return out, err
	}
	if taken {
		return out, ErrTaken
	}
	var by *uuid.UUID
	if r.By != uuid.Nil {
		by = &r.By
	}
	out.ID, err = qs.CreateReservation(ctx, store.CreateReservationParams{OrgID: r.Org, Slug: r.Slug, JigdProject: r.JigdProject,
		RequestedBy: by, OriginProjectID: r.Origin, TtlSeconds: int32(TTL / time.Second)})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return out, ErrTaken
	}
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

// Claim consume la reserva dentro de la transacción (con el contexto de su organización) que inserta el proyecto. Mientras la
// reserva sigue viva su plaza ya está contada; si venció, se vuelve a comprobar la cuota.
func Claim(ctx context.Context, qs store.Querier, q *quota.Service, r Reservation) error {
	live, err := qs.ClaimReservation(ctx, r.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if live {
		return nil
	}
	return q.Check(ctx, qs, r.Org, quota.Projects, 1)
}

// Release suelta la reserva: este intento no escribió nada en jig. Lo que dejó un intento anterior a medias no se pierde: si la
// reserva es Orphan queda vencida, como con Abandon, y si sustituyó la marca de otro origen, la devuelve. Funciona aunque ctx ya
// esté cancelado.
func Release(ctx context.Context, pool *pgxpool.Pool, r Reservation) {
	if r.Orphan {
		Abandon(ctx, pool, r)
		return
	}
	cleanup(ctx, r, func(ctx context.Context) error {
		qs := store.New(pool)
		if err := qs.ReleaseReservation(ctx, r.ID); err != nil || r.other == nil {
			return err
		}
		_, err := qs.CreateReservation(ctx, *r.other)
		return err
	})
}

// Abandon vence la reserva sin borrarla: jig escribió o pudo escribir el proyecto y no quedó registrado. El nombre queda libre
// y el reintento la reconoce (Orphan). Funciona aunque ctx ya esté cancelado.
func Abandon(ctx context.Context, pool *pgxpool.Pool, r Reservation) {
	cleanup(ctx, r, func(ctx context.Context) error { return store.New(pool).AbandonReservation(ctx, r.ID) })
}

// cleanup no devuelve error: quien limpia ya está devolviendo otro, y una reserva que se quede vence sola.
func cleanup(ctx context.Context, r Reservation, f func(context.Context) error) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), r.Org), cleanupTimeout)
	defer cancel()
	if err := f(ctx); err != nil {
		slog.Warn("reservas: no se pudo soltar; vence sola", "reserva", r.ID, "error", err)
	}
}

func same(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
