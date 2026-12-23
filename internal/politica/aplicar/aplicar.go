// Package aplicar cambia los topes de la instalación (internal/politica) y pone al día lo que ya existe. Va aparte porque
// anota en la auditoría, y authz —que lee los topes— no puede depender de ella.
package aplicar

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Change es lo que se pide cambiar; lo que venga en nil se queda como está.
type Change struct {
	MaxVisibility *string `json:"max_visibility,omitempty"` // «public» quita el tope
	PrivateMode   *bool   `json:"private_mode,omitempty"`
	MaxTokenDays  *int    `json:"max_token_days,omitempty"` // 0 quita el tope
}

// Invalid es un cambio que no se entiende.
type Invalid struct{ Msg string }

func (e Invalid) Error() string { return e.Msg }

// ErrLoosens: el cambio afloja algún tope y quien lo pide solo puede endurecer.
var ErrLoosens = errors.New("aflojar un tope de la instalación solo se hace desde el servidor («jighub admin topes»)")

// LimitImpact es lo que hoy está por encima de la visibilidad máxima pedida: ponerla lo cierra.
type LimitImpact struct {
	Projects int `json:"projects"`
	Boards   int `json:"boards"`
	Snippets int `json:"snippets"`
}

// Closes dice si aplicar el cambio cierra algo que existe.
func (i LimitImpact) Closes() bool { return i.Projects+i.Boards+i.Snippets > 0 }

// NeedsConfirm: cerrar lo que existe hay que pedirlo aparte, porque quitar el tope después no lo vuelve a abrir.
type NeedsConfirm struct{ Impact LimitImpact }

func (e NeedsConfirm) Error() string {
	return fmt.Sprintf("esto cierra %d proyectos, %d tableros y %d fragmentos que hoy se ven más; quitar el tope después no los vuelve a abrir: confírmalo",
		e.Impact.Projects, e.Impact.Boards, e.Impact.Snippets)
}

// Options es quién cambia y hasta dónde puede.
type Options struct {
	Loosen  bool        // puede aflojar (la terminal del servidor)
	Confirm bool        // acepta que se cierre lo que hoy está por encima
	Who     audit.Event // el actor y la IP con que queda anotado
	Now     time.Time   // cero: ahora
}

// Result es lo que había, lo que queda y lo que se cerró.
type Result struct {
	Before politica.Limits `json:"before"`
	After  politica.Limits `json:"after"`
	Closed LimitImpact     `json:"closed"`
}

// Check rechaza valores que no existen.
func (c Change) Check() error {
	if v := c.MaxVisibility; v != nil && *v != politica.Public && *v != politica.Internal && *v != politica.Private {
		return Invalid{"La visibilidad máxima es public (sin tope), internal o private."}
	}
	if d := c.MaxTokenDays; d != nil && (*d < 0 || *d > politica.MaxTokenDays) {
		return Invalid{"La caducidad máxima va de 1 a " + strconv.Itoa(politica.MaxTokenDays) + " días, o 0 para no poner tope."}
	}
	if c.MaxVisibility == nil && c.PrivateMode == nil && c.MaxTokenDays == nil {
		return Invalid{"No se pidió cambiar ningún tope."}
	}
	return nil
}

// On es l con el cambio puesto.
func (c Change) On(l politica.Limits) politica.Limits {
	if c.MaxVisibility != nil {
		l.MaxVisibility = *c.MaxVisibility
	}
	if c.PrivateMode != nil {
		l.PrivateMode = *c.PrivateMode
	}
	if c.MaxTokenDays != nil {
		l.MaxTokenDays = *c.MaxTokenDays
	}
	return l
}

// Loosens dice si pasar de before a after afloja alguno.
func Loosens(before, after politica.Limits) bool {
	return politica.Rank(after.MaxVisibility) > politica.Rank(before.MaxVisibility) ||
		before.PrivateMode && !after.PrivateMode ||
		before.MaxTokenDays > 0 && (after.MaxTokenDays == 0 || after.MaxTokenDays > before.MaxTokenDays)
}

// Set aplica el cambio en una transacción: guarda los topes, baja lo que quede por encima y, al entrar en modo privado, apunta
// el cierre en jig de los proyectos públicos. Quien llama reintenta después esos cierres (accounts.RetryPendingCloses); si no,
// los coge la tarea de fondo.
func Set(ctx context.Context, pool *pgxpool.Pool, change Change, opt Options) (Result, error) {
	var res Result
	if err := change.Check(); err != nil {
		return res, err
	}
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	ctx = rls.Maintenance(ctx, "topes de la instalación: rigen sobre todas las organizaciones")
	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('jighub.politica'))"); err != nil {
		return res, err
	}
	q := store.New(tx)
	if res.Before, err = politica.Read(ctx, q); err != nil {
		return res, err
	}
	res.After = change.On(res.Before)
	if !opt.Loosen && Loosens(res.Before, res.After) {
		return res, ErrLoosens
	}
	if res.Closed, err = measure(ctx, tx, res.After.MaxVisibility); err != nil {
		return res, err
	}
	if res.Closed.Closes() && !opt.Confirm {
		return res, NeedsConfirm{res.Closed}
	}
	if err := save(ctx, tx, res.Before, res.After, opt.Now); err != nil {
		return res, err
	}
	if res.Closed.Closes() {
		if err := closeAbove(ctx, tx, q, res.After.MaxVisibility, opt.Who); err != nil {
			return res, err
		}
	}
	if res.After.PrivateMode && !res.Before.PrivateMode {
		if _, err := tx.Exec(ctx, `INSERT INTO jig_pending_closes (jigd_project)
			SELECT DISTINCT jigd_project FROM projects WHERE visibility = 'public'
			ON CONFLICT (jigd_project) DO UPDATE SET confirm_only = false, version = EXCLUDED.version`); err != nil {
			return res, err
		}
	}
	if res.After != res.Before {
		e := opt.Who
		e.Action, e.ResourceKind, e.ResourceID = audit.InstanceCaps, "instance", "topes"
		e.Detail = map[string]any{"antes": res.Before, "después": res.After, "cerrado": res.Closed}
		if err := audit.Write(ctx, q, e); err != nil {
			return res, err
		}
	}
	return res, tx.Commit(ctx)
}

// measure cuenta lo que hoy está por encima de esa visibilidad.
func measure(ctx context.Context, tx pgx.Tx, most string) (i LimitImpact, err error) {
	if most == politica.Public {
		return i, nil
	}
	err = tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM projects WHERE jighub_rango(visibility) > jighub_rango($1)),
		(SELECT count(*) FROM boards WHERE jighub_rango(visibility) > jighub_rango($1)),
		(SELECT count(*) FROM snippets WHERE visibility = 'publico')`, most).Scan(&i.Projects, &i.Boards, &i.Snippets)
	return i, err
}

// save deja en instance_settings lo de after. «Desde» del tope de días se fija al pasar de sin tope a con tope y ahí se queda,
// como en las reglas de una organización: acortarlo no devuelve el plazo de gracia a lo que ya estaba bloqueado.
func save(ctx context.Context, tx pgx.Tx, before, after politica.Limits, now time.Time) error {
	put := func(key, value string) error {
		if value == "" {
			_, err := tx.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, key)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now()`, key, value)
		return err
	}
	visibility, private, days := "", "", ""
	if after.MaxVisibility != politica.Public {
		visibility = after.MaxVisibility
	}
	if after.PrivateMode {
		private = "true"
	}
	if after.MaxTokenDays > 0 {
		days = strconv.Itoa(after.MaxTokenDays)
	}
	if err := put(politica.SettingMaxVisibility, visibility); err != nil {
		return err
	}
	if err := put(politica.SettingPrivateMode, private); err != nil {
		return err
	}
	if err := put(politica.SettingTokenDays, days); err != nil {
		return err
	}
	switch {
	case after.MaxTokenDays == 0:
		return put(politica.SettingTokenSince, "")
	case before.MaxTokenDays == 0:
		return put(politica.SettingTokenSince, now.UTC().Format(time.RFC3339Nano)) // con fracción: lo emitido en ese mismo segundo también es anterior
	}
	return nil
}

// closeAbove baja al tope lo que esté por encima. Los disparadores de la base apuntan el cierre en jig y bajan las copias.
func closeAbove(ctx context.Context, tx pgx.Tx, q *store.Queries, most string, who audit.Event) error {
	rows, err := tx.Query(ctx, `WITH above AS (
			SELECT id, org_id, slug, visibility FROM projects WHERE jighub_rango(visibility) > jighub_rango($1) FOR UPDATE)
		UPDATE projects p SET visibility = $1 FROM above a WHERE p.id = a.id RETURNING a.org_id, a.slug, a.visibility`, most)
	if err != nil {
		return err
	}
	type closed struct {
		Org    uuid.UUID
		Slug   string
		Before string
	}
	projects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[closed])
	if err != nil {
		return err
	}
	for _, p := range projects {
		e := who
		org := p.Org
		e.OrgID = &org
		e.Action, e.ResourceKind, e.ResourceID = audit.ProjectVisibility, "project", p.Slug
		e.Detail = map[string]any{"antes": p.Before, "después": most, "porque": "tope de la instalación"}
		if err := audit.Write(ctx, q, e); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE boards SET visibility = $1 WHERE jighub_rango(visibility) > jighub_rango($1)`, most); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE snippets SET visibility = 'secreto' WHERE visibility = 'publico'`)
	return err
}
