// Package reservas aparta en la organización destino el nombre y la plaza de cuota de un proyecto antes de pedirle a jig que lo
// escriba (crear y derivar). Primero la base y después jig: jig no tiene borrado de proyectos, así que un alta que la base va a
// rechazar (seguridad por filas, cuota, nombre) tiene que rechazarse antes de que exista nada en jig.
//
// El ciclo es Take (antes de jig), Claim (en la transacción que inserta el proyecto) y, si algo falla, Release cuando jig
// seguro que no escribió nada o Abandon cuando pudo escribirlo. Una reserva vencida o abandonada no cuenta en la cuota ni
// bloquea el nombre; quien vuelve a pedirlo desde el mismo origen la recibe marcada como Orphan y puede registrar lo que jig
// ya tiene sin copiarlo otra vez.
//
// El nombre de un proyecto solo es único dentro de su dueño; el de jig lo es en toda la instalación. TakeFree elige uno que no
// use nadie.
//
// Todo corre con el contexto de la organización destino (internal/rls). La única excepción es leer si el nombre de jig lo usa
// alguna organización: sin eso, quien lo vuelve a escribir en jig quedaría enseñado en la fila ajena.
package reservas

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// TTL es cuánto vale una reserva: bastante más que el plazo más largo de una escritura en jig (una copia, 5 minutos).
const TTL = 30 * time.Minute

// cleanupTimeout es el plazo para soltar una reserva cuando la petición que la tomó ya no está.
const cleanupTimeout = 10 * time.Second

// ErrTaken: el nombre ya lo usa (o lo está creando) otro proyecto de la organización o de jig.
var ErrTaken = idioma.NuevoError(textos.ProyectoBaseBNombreEnUso)

// Un token hacia jigd nombra el proyecto y vive hasta 5 minutos (tokens.AccessTTL); jigd no mira la reclamación `project_id`
// (docs/PETICIONES-A-JIG.md, RA1). Creado otro con el nombre de uno recién borrado, el token del borrado valdría en el nuevo:
// el nombre de jig espera a que caduquen.
const (
	// NameCooldown es cuánto espera: la vida de un token y un margen por relojes.
	NameCooldown = 6 * time.Minute
	// CoolingDetail marca en el detalle de «project.deleted» (con `jigd`, el nombre) que ese borrado tiene que esperar: lo
	// pone quien borra cuando jig va por red, que es cuando acepta tokens de fuera.
	CoolingDetail = "nombre_en_espera"
)

// ErrCooling: el nombre de jig es el de un proyecto borrado hace menos de NameCooldown.
var ErrCooling = idioma.NuevoError(textos.ProyectoBaseBEnfriando)

// El tope por acción y fecha usa el índice de la auditoría, que es solo de altas y sirve igual para todas las réplicas.
const justDeleted = `SELECT EXISTS (SELECT 1 FROM audit_events
WHERE action = 'project.deleted' AND at > now() - make_interval(secs => $1::int)
  AND detail ->> $2::text = 'true' AND jighub_clave(detail ->> 'jigd') = jighub_clave($3::text))`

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
	// JigdProject es el nombre en jig que quedó apartado.
	JigdProject string
	// Orphan: sustituye a una reserva vencida del mismo nombre y origen, o sea, un intento que se quedó a medias: jig puede
	// tener ya el proyecto.
	Orphan bool
	// other: la marca de un intento a medias de otro origen, con el mismo nombre, que esta reserva sustituyó.
	other *store.CreateReservationParams
}

// pickTries es cuántos nombres de jig se miran antes de dar el nombre por no disponible.
const pickTries = 8

// El intento a medias de este mismo nombre: jig puede tener ya el proyecto con el nombre que se le puso entonces.
const ownStale = `SELECT jigd_project FROM project_reservations
WHERE org_id = $1 AND jighub_clave(slug) = jighub_clave($2::text) AND expires_at <= now()`

const nameHeld = `SELECT EXISTS (SELECT 1 FROM projects WHERE jighub_clave(jigd_project) = jighub_clave($1::text))
    OR EXISTS (SELECT 1 FROM project_reservations WHERE jighub_clave(jigd_project) = jighub_clave($1::text) AND expires_at > now())`

// Como justDeleted, pero solo si ninguno de esos borrados fue de la organización $4: la suya espera (ErrCooling).
const deletedElsewhere = `SELECT count(*) > 0 AND NOT coalesce(bool_or(org_id = $4), false) FROM audit_events
WHERE action = 'project.deleted' AND at > now() - make_interval(secs => $1::int)
  AND detail ->> $2::text = 'true' AND jighub_clave(detail ->> 'jigd') = jighub_clave($3::text)`

// TakeFree es Take con el nombre de jig que toque: r.JigdProject, el preferido, o, si lo usa otro, uno que no use nadie. inJig
// son los que jigd ya tiene. Si otro se lo lleva entre elegirlo y apartarlo, se elige otra vez. Reservation.JigdProject dice
// cuál quedó.
func TakeFree(ctx context.Context, pool *pgxpool.Pool, q *quota.Service, r Request, inJig []string) (res Reservation, err error) {
	preferred := r.JigdProject
	for try := 0; try < 3; try++ {
		r.JigdProject = preferred
		if r.JigdProject, err = pick(ctx, pool, r, inJig); err != nil {
			return Reservation{Org: r.Org}, err
		}
		if res, err = Take(ctx, pool, q, r); !errors.Is(err, ErrTaken) {
			break
		}
	}
	return res, err
}

func pick(ctx context.Context, pool *pgxpool.Pool, r Request, inJig []string) (string, error) {
	all := rls.Maintenance(ctx, "reservas: si ese nombre de jig lo usa otro, en cualquier organización") // idioma: no: motivo interno de RLS
	held := func(name string) (yes bool, err error) {
		if err = pool.QueryRow(all, nameHeld, name).Scan(&yes); err != nil || yes {
			return yes, err
		}
		err = pool.QueryRow(all, deletedElsewhere, int32(NameCooldown/time.Second), CoolingDetail, name, r.Org).Scan(&yes)
		return yes, err
	}
	var mine string
	err := pool.QueryRow(rls.WithOrg(ctx, r.Org), ownStale, r.Org, r.Slug).Scan(&mine)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if mine != "" {
		if yes, err := held(mine); err != nil || !yes {
			return mine, err
		}
	}
	for n := range pickTries {
		name := r.JigdProject
		if n > 0 { // siempre el mismo para la misma organización y nombre
			sum := sha256.Sum256([]byte("jighub/nombre-en-jig\x00" + r.Org.String() + "\x00" + nombres.Key(r.Slug) + "\x00" + strconv.Itoa(n)))
			name += "-" + hex.EncodeToString(sum[:3])
		}
		if slices.ContainsFunc(inJig, func(x string) bool { return strings.EqualFold(x, name) }) {
			continue
		}
		if yes, err := held(name); err != nil || !yes {
			return name, err
		}
	}
	return "", ErrTaken
}

// Take comprueba cuota y nombre libre en la organización destino y la aparta. Devuelve *quota.Exceeded, ErrTaken o ErrCooling
// si no cabe.
// q puede ser nil (nada se limita).
func Take(ctx context.Context, pool *pgxpool.Pool, q *quota.Service, r Request) (Reservation, error) {
	out := Reservation{Org: r.Org, JigdProject: r.JigdProject}
	// Antes de abrir la transacción: no pide una segunda conexión del pool con la primera ocupada.
	used, err := store.New(pool).JigdNameRegistered(rls.Maintenance(ctx, "reservas: el nombre de jig que registró cualquier organización"), r.JigdProject) // idioma: no: motivo interno de RLS
	if err != nil {
		return out, err
	}
	if used {
		return out, ErrTaken
	}
	// En cualquier organización: el nombre en jig es de toda la instalación, y la borrada puede haber dejado el suyo libre.
	var cooling bool
	if err := pool.QueryRow(rls.Maintenance(ctx, "reservas: si ese nombre de jig se borró hace un momento, en cualquier organización"), // idioma: no: motivo interno de RLS
		justDeleted, int32(NameCooldown/time.Second), CoolingDetail, r.JigdProject).Scan(&cooling); err != nil {
		return out, err
	}
	if cooling {
		return out, ErrCooling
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
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	// Otra organización pudo registrar ese nombre de jig entre la comprobación y la reserva.
	used, err = store.New(pool).JigdNameRegistered(rls.Maintenance(ctx, "reservas: el nombre de jig que registró cualquier organización"), r.JigdProject) // idioma: no: motivo interno de RLS
	if err == nil && used {
		err = ErrTaken
	}
	if err != nil {
		Release(ctx, pool, out)
	}
	return out, err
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
