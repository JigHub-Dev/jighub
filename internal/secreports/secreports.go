// Package secreports son los reportes de seguridad privados de un proyecto (docs/diseno/REPORTES-DE-SEGURIDAD.md).
//
// Quién ve y quién cambia cada reporte se decide aquí: lo ven quien lo envió y quien mantiene; el resto solo ve el aviso ya
// publicado, y solo sus campos públicos. Las capas de arriba dicen quién es quien mira (Who) y no vuelven a decidirlo.
package secreports

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Estados de un reporte.
const (
	Open      = "abierto"
	Accepted  = "aceptado"
	Dismissed = "descartado"
	Published = "publicado"
)

// Topes. Los de texto van en bytes, como en la base; los títulos, en caracteres.
const (
	MaxTitle      = 200
	MaxBody       = 20000
	MaxMessage    = 10000
	MaxNote       = 4000
	MaxMessages   = 100
	MaxPerDay     = 3
	MaxUnseen     = 200
	MaxPerProject = 500
)

var (
	ErrNotFound = idioma.NuevoError(textos.ProyectoBaseBReporteNoExiste)
	ErrState    = idioma.NuevoError(textos.ProyectoBaseBReporteCambio)
)

// Invalid es un dato que no vale; Limit, un tope alcanzado. El texto dice qué hacer.
type (
	Invalid struct{ aviso }
	Limit   struct{ aviso }
)

// aviso es lo que dicen Invalid y Limit, en el idioma que se pida.
type aviso struct{ dice func(context.Context) string }

func (a aviso) Error() string { return a.dice(textos.ProyectoBaseBEnEspanol) }

// Mensaje es Error en el idioma de ctx.
func (a aviso) Mensaje(ctx context.Context) string { return a.dice(ctx) }

func invalid(dice func(context.Context) string) Invalid { return Invalid{aviso{dice}} }
func limit(dice func(context.Context) string) Limit     { return Limit{aviso{dice}} }

// sobre es un texto que nombra un campo del formulario.
func sobre(t idioma.Con1[string], label idioma.Texto) func(context.Context) string {
	return func(ctx context.Context) string { return t.T(ctx, label.T(ctx)) }
}

// overDay es el Limit del cupo de 24 horas: además dice cuánto falta (tope.RetryIn). errors.As lo da como Limit.
type overDay struct {
	msg  Limit
	wait time.Duration
}

func (e overDay) Error() string          { return e.msg.Error() }
func (e overDay) RetryIn() time.Duration { return e.wait }

// Mensaje es Error en el idioma de ctx.
func (e overDay) Mensaje(ctx context.Context) string { return e.msg.Mensaje(ctx) }
func (e overDay) As(target any) bool {
	l, ok := target.(*Limit)
	if ok {
		*l = e.msg
	}
	return ok
}

// Who es quien mira o escribe. El valor cero es una visita sin sesión.
type Who struct {
	ID         uuid.UUID
	Name       string
	Maintainer bool // mantiene el proyecto
}

// Report es un reporte. Con Private falso solo vienen el aviso publicado, el estado y las fechas.
type Report struct {
	ID         uuid.UUID
	Private    bool // quien mira lo envió o mantiene: ve la conversación
	ReporterID uuid.UUID
	Reporter   string
	Title      string
	Body       string
	Affected   string
	Credit     bool
	State      string
	StateNote  string
	Advisory   Advisory
	Created    time.Time
	Updated    time.Time
	Published  time.Time
}

// Advisory es lo que se publica.
type Advisory struct {
	Title    string
	Body     string
	Affected string
	Credit   string // nombre de quien lo reportó, si se le nombra
	FixedTx  int64  // el @N que lo arregla; 0 si aún no lo hay
}

// Message es un mensaje de la conversación privada.
type Message struct {
	Author     string
	Maintainer bool
	Body       string
	Created    time.Time
}

// Input es lo que escribe quien reporta.
type Input struct {
	Title    string
	Body     string
	Affected string
	Credit   bool
}

// Service guarda los reportes. La base separa por organización; el contexto de la petición dice cuál.
type Service struct {
	pool   *pgxpool.Pool
	Purged *purgados.List // nil: no se anota lo borrado
}

// New arma el servicio.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// text normaliza y comprueba un texto escrito por una persona.
func text(label idioma.Texto, v string, max int, required bool) (string, error) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	switch {
	case v == "" && required:
		return "", invalid(sobre(textos.ProyectoBaseBReporteFalta, label))
	case !utf8.ValidString(v) || strings.ContainsRune(v, 0):
		return "", invalid(sobre(textos.ProyectoBaseBReporteNoGuardable, label))
	case len(v) > max:
		return "", invalid(sobre(textos.ProyectoBaseBReporteLargo, label))
	}
	return v, nil
}

// title es text de una línea, con su tope en caracteres.
func title(label idioma.Texto, v string, required bool) (string, error) {
	v, err := text(label, strings.Join(strings.Fields(v), " "), MaxTitle*4, required)
	if err == nil && utf8.RuneCountInString(v) > MaxTitle {
		err = invalid(sobre(textos.ProyectoBaseBReporteLargo, label))
	}
	return v, err
}

// Create guarda un reporte nuevo de who.
func (s *Service) Create(ctx context.Context, project uuid.UUID, who Who, in Input) (uuid.UUID, error) {
	var id uuid.UUID
	if who.ID == uuid.Nil {
		return id, ErrNotFound
	}
	var err error
	if in.Title, err = title(textos.ProyectoBaseBElTitulo, in.Title, true); err != nil {
		return id, err
	}
	if in.Body, err = text(textos.ProyectoBaseBLaExplicacion, in.Body, MaxBody, true); err != nil {
		return id, err
	}
	if in.Affected, err = title(textos.ProyectoBaseBLasVersiones, in.Affected, false); err != nil {
		return id, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// En fila por proyecto: dos envíos a la vez no pasan juntos un tope.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('secreport:' || $1::text, 0))`, project); err != nil {
			return err
		}
		var mine, unseen, total int
		var oldest *time.Time // el más viejo de los míos en las últimas 24 horas
		if err := tx.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE reporter_id = $2 AND created_at > now() - interval '24 hours'),
			count(*) FILTER (WHERE state = 'abierto'), count(*),
			min(created_at) FILTER (WHERE reporter_id = $2 AND created_at > now() - interval '24 hours')
			FROM security_reports WHERE project_id = $1`, project, who.ID).Scan(&mine, &unseen, &total, &oldest); err != nil {
			return err
		}
		switch {
		case mine >= MaxPerDay && oldest != nil:
			wait := max(time.Until(oldest.Add(24*time.Hour)), time.Second)
			return overDay{limit(func(ctx context.Context) string {
				return textos.ProyectoBaseBReporteCupo.T(ctx, MaxPerDay, tope.Wait(wait))
			}), wait}
		case unseen >= MaxUnseen || total >= MaxPerProject:
			return limit(textos.ProyectoBaseBReporteSinAtender.T)
		}
		return tx.QueryRow(ctx, `INSERT INTO security_reports (project_id, reporter_id, reporter_name, title, body, affected, credit)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, project, who.ID, who.Name, in.Title, in.Body, in.Affected, in.Credit).Scan(&id)
	})
	return id, err
}

const columns = `id, reporter_id, reporter_name, title, body, affected, credit, state, state_note,
	advisory_title, advisory_body, advisory_affected, advisory_credit, fixed_tx, created_at, updated_at, published_at`

// scan lee un reporte y lo recorta a lo que who puede ver.
func scan(row pgx.Row, who Who) (Report, error) {
	var (
		r         Report
		reporter  *uuid.UUID
		fixed     *int64
		published *time.Time
	)
	if err := row.Scan(&r.ID, &reporter, &r.Reporter, &r.Title, &r.Body, &r.Affected, &r.Credit, &r.State, &r.StateNote,
		&r.Advisory.Title, &r.Advisory.Body, &r.Advisory.Affected, &r.Advisory.Credit, &fixed, &r.Created, &r.Updated, &published); err != nil {
		return Report{}, err
	}
	if reporter != nil {
		r.ReporterID = *reporter
	}
	if fixed != nil {
		r.Advisory.FixedTx = *fixed
	}
	if published != nil {
		r.Published = *published
	}
	r.Private = who.Maintainer || who.ID != uuid.Nil && r.ReporterID == who.ID
	if !r.Private {
		// Lo público es solo el aviso. Se construye de cero: un campo nuevo no se cuela por olvido.
		r = Report{ID: r.ID, State: r.State, Advisory: r.Advisory, Published: r.Published}
	}
	return r, nil
}

// List devuelve lo que who puede ver: todo si mantiene; si no, lo suyo y lo publicado.
func (s *Service) List(ctx context.Context, project uuid.UUID, who Who) ([]Report, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM security_reports
		WHERE project_id = $1 AND ($2 OR state = 'publicado' OR reporter_id = $3)
		ORDER BY created_at DESC, id LIMIT $4`, project, who.Maintainer, nullable(who.ID), MaxPerProject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		r, err := scan(rows, who)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// nullable deja que la visita sin sesión no coincida con ningún reporte (tampoco con los de cuentas borradas).
func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Get devuelve un reporte y, si who puede verla, su conversación.
func (s *Service) Get(ctx context.Context, project, id uuid.UUID, who Who) (Report, []Message, error) {
	r, err := scan(s.pool.QueryRow(ctx, `SELECT `+columns+` FROM security_reports WHERE project_id = $1 AND id = $2`, project, id), who)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !r.Private && r.State != Published {
		return Report{}, nil, ErrNotFound
	}
	if err != nil || !r.Private {
		return r, nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT author_name, maintainer, body, created_at FROM security_report_messages
		WHERE project_id = $1 AND report_id = $2 ORDER BY id LIMIT $3`, project, id, MaxMessages)
	if err != nil {
		return Report{}, nil, err
	}
	msgs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m Message, err error) {
		err = row.Scan(&m.Author, &m.Maintainer, &m.Body, &m.Created)
		return m, err
	})
	return r, msgs, err
}

// lock lee el reporte bloqueando su fila.
func lock(ctx context.Context, tx pgx.Tx, project, id uuid.UUID, who Who) (Report, error) {
	r, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM security_reports WHERE project_id = $1 AND id = $2 FOR UPDATE`, project, id), who)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !r.Private {
		return Report{}, ErrNotFound
	}
	return r, err
}

// Reply añade un mensaje a la conversación. Devuelve el reporte, para avisar a la otra parte.
func (s *Service) Reply(ctx context.Context, project, id uuid.UUID, who Who, body string) (r Report, err error) {
	if who.ID == uuid.Nil {
		return r, ErrNotFound
	}
	body, bad := text(textos.ProyectoBaseBElMensaje, body, MaxMessage, true)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if r, err = lock(ctx, tx, project, id, who); err != nil {
			return err
		}
		if bad != nil { // después del permiso: a quien no lo ve no se le dice nada del formulario
			return bad
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM security_report_messages WHERE report_id = $1`, id).Scan(&n); err != nil {
			return err
		}
		if n >= MaxMessages {
			return limit(textos.ProyectoBaseBConversacionLlena.T)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO security_report_messages (report_id, project_id, author_id, author_name, maintainer, body)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, project, who.ID, who.Name, who.Maintainer, body); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE security_reports SET updated_at = now() WHERE id = $1`, id)
		return err
	})
	return r, err
}

// moves son los cambios de estado que hace quien mantiene. Publicar y retirar van por Publish y Withdraw.
var moves = map[string][]string{
	Open:      {Accepted, Dismissed},
	Accepted:  {Dismissed},
	Dismissed: {Open},
}

// SetState acepta, descarta (con motivo) o vuelve a abrir un reporte.
func (s *Service) SetState(ctx context.Context, project, id uuid.UUID, who Who, to, note string) (r Report, err error) {
	if !who.Maintainer {
		return r, ErrNotFound
	}
	note, bad := text(textos.ProyectoBaseBElMotivo, note, MaxNote, to == Dismissed)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if r, err = lock(ctx, tx, project, id, who); err != nil {
			return err
		}
		if bad != nil {
			return bad
		}
		allowed := false
		for _, m := range moves[r.State] {
			allowed = allowed || m == to
		}
		if !allowed {
			return ErrState
		}
		r.State, r.StateNote = to, note
		_, err := tx.Exec(ctx, `UPDATE security_reports SET state = $2, state_note = $3, updated_at = now() WHERE id = $1`, id, to, note)
		return err
	})
	return r, err
}

// Publish publica (o corrige) el aviso de un reporte aceptado. name nombra a quien reportó, solo si lo permitió.
func (s *Service) Publish(ctx context.Context, project, id uuid.UUID, who Who, a Advisory, name bool) (r Report, err error) {
	if !who.Maintainer {
		return r, ErrNotFound
	}
	check := func() (err error) {
		if a.Title, err = title(textos.ProyectoBaseBElTituloAviso, a.Title, true); err != nil {
			return err
		}
		if a.Body, err = text(textos.ProyectoBaseBElTextoAviso, a.Body, MaxBody, true); err != nil {
			return err
		}
		if a.Affected, err = title(textos.ProyectoBaseBLasVersiones, a.Affected, false); err != nil {
			return err
		}
		if a.FixedTx < 0 {
			return invalid(textos.ProyectoBaseBArregloEsNumero.T)
		}
		return nil
	}
	bad := check()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if r, err = lock(ctx, tx, project, id, who); err != nil {
			return err
		}
		if r.State != Accepted && r.State != Published {
			return ErrState
		}
		if bad != nil {
			return bad
		}
		a.Credit = ""
		if name && r.Credit {
			a.Credit = r.Reporter
		}
		var fixed *int64
		if a.FixedTx > 0 {
			fixed = &a.FixedTx
		}
		r.State, r.Advisory = Published, a
		_, err := tx.Exec(ctx, `UPDATE security_reports SET state = 'publicado', state_note = '', advisory_title = $2, advisory_body = $3,
			advisory_affected = $4, advisory_credit = $5, fixed_tx = $6, published_at = coalesce(published_at, now()), updated_at = now()
			WHERE id = $1`, id, a.Title, a.Body, a.Affected, a.Credit, fixed)
		return err
	})
	return r, err
}

// Withdraw retira un aviso publicado: el reporte vuelve a aceptado y el borrador del aviso se conserva.
func (s *Service) Withdraw(ctx context.Context, project, id uuid.UUID, who Who) (r Report, err error) {
	if !who.Maintainer {
		return r, ErrNotFound
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if r, err = lock(ctx, tx, project, id, who); err != nil {
			return err
		}
		if r.State != Published {
			return ErrState
		}
		r.State = Accepted
		_, err := tx.Exec(ctx, `UPDATE security_reports SET state = 'aceptado', published_at = NULL, updated_at = now() WHERE id = $1`, id)
		return err
	})
	return r, err
}

// Delete borra un reporte y su conversación.
func (s *Service) Delete(ctx context.Context, project, id uuid.UUID, who Who) error {
	if !who.Maintainer {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM security_reports WHERE project_id = $1 AND id = $2`, project, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return s.Purged.Record(ctx, store.New(tx), purgados.NewRow(purgados.Report, project, id)) // lo último antes de confirmar
	})
}

// Export son los reportes que envió una persona, para «Mis datos». ctx tiene que ver todas las organizaciones.
func Export(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]byte, error) {
	var out json.RawMessage
	err := pool.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'titulo', title,
		'texto', body, 'afectadas', affected, 'estado', state, 'fecha', created_at, 'solo_tuyo', true) ORDER BY created_at), '[]')
		FROM security_reports WHERE reporter_id = $1`, user).Scan(&out)
	return out, err
}
