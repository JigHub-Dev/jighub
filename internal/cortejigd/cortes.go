// Package cortejigd deja sin valor en jigd lo ya firmado para quien pierde acceso. Quién, se apunta en la misma transacción del
// cambio (disparadores de la migración cortes_de_jigd e internal/accounts); aquí se manda `token_revoke` y se marca el apunte.
package cortejigd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/timbre"
)

// Jigd es lo que se le pide a jigd (lo cumple *jigd.Client).
type Jigd interface {
	Call(ctx context.Context, op string, args map[string]any, out any) error
}

const (
	// cadencia es lo que se tarda en volver a mirar con algo sin cortar, o sin timbre que avise. Con él y sin nada pendiente solo
	// queda la red de cada pasoLento.
	cadencia  = time.Second
	pasoLento = time.Minute
	// limpieza es cada cuánto se borra lo vencido, que nadie lee.
	limpieza = 5 * time.Minute
	// caducidad: pasado esto, lo firmado ya venció solo (vale 5 minutos) y el apunte se tira.
	caducidad = 10 * time.Minute
	// Cuánto se recuerda si jigd corta: el sí más que el no, para notar pronto una actualización.
	recuerdaSi = time.Minute
	recuerdaNo = 10 * time.Second
	plazo      = 5 * time.Second
	porPasada  = 500
	// fallosSeguidos: con tantos cortes fallidos a la vez se deja la tanda para la siguiente.
	fallosSeguidos = 5
	// intentos de bloquear los proyectos de un token mientras algo los está escribiendo.
	intentos = 8
	// sonda no es de nadie, y con before=1 no corta nada: solo dice si jigd entiende la orden.
	sonda = "jighub-sonda"
)

// Cortes manda los cortes apuntados. Sin JigD no corta, y Puede dice que no.
type Cortes struct {
	DB   *pgxpool.Pool
	JigD Jigd
	// Timbre avisa de lo que se apunta; sin él se pregunta cada segundo.
	Timbre *timbre.Timbre

	mu      sync.Mutex
	visto   time.Time
	puede   bool
	sonda   error // con qué falló la última sonda
	avisado time.Time
}

// Puede dice si este jigd corta al momento (principal @304 o posterior). Se comprueba pidiéndoselo, no por su número: jigd no
// lo anuncia en `ping` y los troncos de versión numeran aparte. Mientras sea que no, `jh jig` está apagado.
func (c *Cortes) Puede(ctx context.Context) bool {
	if c == nil || c.JigD == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	vale := recuerdaNo
	if c.puede {
		vale = recuerdaSi
	}
	if !c.visto.IsZero() && time.Since(c.visto) < vale {
		return c.puede
	}
	// Sin la cancelación de quien pregunta: cerrar la pestaña no puede quedar recordado como «este jigd no corta».
	ctx, listo := context.WithTimeout(context.WithoutCancel(ctx), plazo)
	defer listo()
	c.sonda = Revocar(ctx, c.JigD, Corte{Sub: sonda, Antes: time.Unix(1, 0)})
	c.puede = c.sonda == nil
	c.visto = time.Now()
	return c.puede
}

// porQueNo dice por qué no se puede cortar. Solo se pide actualizar jigd cuando él contesta que no conoce la orden: al
// arrancar jighub antes que jigd, o sin poder entrar en él, la sonda falla por otra cosa.
func (c *Cortes) porQueNo() error {
	c.mu.Lock()
	err := c.sonda
	c.mu.Unlock()
	var refused *jigd.Error
	switch {
	case errors.Is(err, jigd.ErrUnavailable):
		return fmt.Errorf("jigd todavía no contesta: %w", err) // idioma: no
	case errors.As(err, &refused) && refused.Code == jigd.CodeOutdated:
		return fmt.Errorf("este jigd no entiende token_revoke: actualízalo (principal @304 o posterior)") // idioma: no
	}
	return fmt.Errorf("jigd no aceptó la comprobación de token_revoke: %w", err) // idioma: no
}

// Corte es lo que se deja sin valor en jigd. Solo con Sub y Antes: todo lo de esa cuenta, en todos los proyectos.
type Corte struct {
	Sub string // el `sub` del token: el nombre de la cuenta
	// Antes: lo emitido antes de este instante. Cero es «ahora».
	Antes time.Time
	// Proyecto (J4, capacidad `token_revoke_project`): solo en ese proyecto de jig.
	Proyecto string
	// JTI (J4, capacidad `token_revoke_jti`): solo esos tokens, sin Antes; Vence es el mayor vencimiento de ellos.
	JTI   []string
	Vence time.Time
}

// ErrSinCorteFino: este jigd solo sabe cortar la cuenta entera. No se envía nada; lo emitido caduca solo en 5 minutos.
var ErrSinCorteFino = errors.New("jigd no sabe cortar solo un proyecto o un token") // idioma: no

// Revocar es el único sitio de jighub que envía `token_revoke`. Va al momento y sin reintentos: con cola, Encolar. El token de
// `all:tokens` que firma la llamada vive segundos, no se guarda ni se registra.
func Revocar(ctx context.Context, jd Jigd, c Corte) error {
	if c.Sub == "" {
		return errors.New("jigd: falta a quién cortar") // idioma: no
	}
	args := map[string]any{"sub": c.Sub}
	falta := ""
	if len(c.JTI) > 0 {
		falta = "token_revoke_jti"
		args["jti"], args["exp"] = c.JTI, c.Vence.Unix()
	} else {
		if c.Antes.IsZero() {
			c.Antes = time.Now().Add(time.Second) // `iat` va en segundos enteros
		}
		args["before"] = c.Antes.Unix()
		if c.Proyecto != "" {
			falta = "token_revoke_project"
			args["project"] = c.Proyecto
		}
	}
	if falta != "" { // un jigd sin la capacidad ignora el argumento y cortaría de más
		var ping struct {
			Capabilities []string `json:"capabilities"`
		}
		if err := jd.Call(ctx, "ping", nil, &ping); err != nil {
			return err
		}
		if !slices.Contains(ping.Capabilities, falta) {
			return ErrSinCorteFino
		}
	}
	return jd.Call(ctx, "token_revoke", args, nil)
}

// Encolar apunta que a `sub` se le corta todo lo emitido, con reintentos. Con la transacción del cambio, solo si se confirma.
func Encolar(ctx context.Context, q interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, sub string) error {
	_, err := q.Exec(ctx, `INSERT INTO jigd_cortes (sub) VALUES ($1)`, sub)
	return err
}

// Run manda lo pendiente hasta que se apague. Con varios procesos cada uno lo intenta: cortar dos veces no cambia nada.
func (c *Cortes) Run(ctx context.Context) {
	oye := c.Timbre.Oir(timbre.Cortes)
	var limpio time.Time
	for {
		var err error
		if time.Since(limpio) >= limpieza {
			if err = c.Limpiar(ctx); err == nil {
				limpio = time.Now()
			}
		}
		quedan, perr := c.pasar(ctx)
		err = errors.Join(err, perr)
		if err != nil && ctx.Err() == nil && time.Since(c.avisado) > time.Minute {
			c.avisado = time.Now()
			slog.Warn("no se pudieron cortar en jigd los tokens ya firmados: se reintenta; caducan solos en 5 minutos", "error", err)
		}
		espera, avisan := pasoLento, oye
		if err != nil || quedan || !c.Timbre.Vivo() { // a su ritmo, avisen o no
			espera, avisan = cadencia, nil
		}
		t := time.NewTimer(espera)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-avisan:
			t.Stop()
		case <-t.C:
		}
	}
}

// Foto es qué había confirmado la base en este momento (tokens.Registro). Con una transacción abierta va por ella.
func (c *Cortes) Foto(ctx context.Context) (string, error) {
	if c == nil || c.DB == nil {
		return "", nil
	}
	const q = `SELECT pg_current_snapshot()::text`
	var foto string
	if tx, ok := db.TxFrom(ctx); ok {
		return foto, tx.QueryRow(ctx, q).Scan(&foto)
	}
	return foto, c.DB.QueryRow(ctx, q).Scan(&foto)
}

// Anotar apunta qué alcanza un token hacia jigd antes de que se entregue (tokens.Registro). Los proyectos quedan bloqueados
// contra un cierre hasta confirmar (FOR SHARE), y si alguno se cerró después de `foto` no apunta nada y los devuelve: así un
// cierre va antes, y el token sale sin el proyecto, o después, y encuentra el apunte. No espera un cerrojo con otros tomados
// (NOWAIT): no puede entrar en un interbloqueo con quien cierra varios proyectos en otro orden.
func (c *Cortes) Anotar(ctx context.Context, foto, sub, jti, alcances string, vence time.Time) ([]string, error) {
	if c == nil || c.DB == nil {
		return nil, nil
	}
	proyectos, todos := []string{}, false
	for _, a := range strings.Fields(alcances) {
		if nombre, _, _, ok := scope.Parse(a); ok {
			proyectos = append(proyectos, nombre)
		} else if strings.HasPrefix(a, scope.All("")) {
			todos = true
		}
	}
	if len(proyectos) == 0 && !todos {
		return nil, nil
	}
	ctx = rls.Maintenance(ctx, "cortes de jigd: bloquear y apuntar lo que alcanza lo firmado") // idioma: no
	espera := 25 * time.Millisecond
	for n := 1; ; n++ {
		cerrados, err := c.anotar(ctx, proyectos, todos, foto, sub, jti, vence)
		var pg *pgconn.PgError
		if n == intentos || !errors.As(err, &pg) || pg.Code != "55P03" { // lock_not_available
			return cerrados, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(espera):
		}
		espera = min(2*espera, 400*time.Millisecond)
	}
}

func (c *Cortes) anotar(ctx context.Context, proyectos []string, todos bool, foto, sub, jti string, vence time.Time) ([]string, error) {
	tx, err := db.Begin(ctx, c.DB) // dentro de la del refresco es un SAVEPOINT: no se pide otra conexión
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Si hereda lo que ve la transacción de fuera, aquí se ven todas las filas y al acabar se deja como estaba: un FOR SHARE
	// sobre filas que la seguridad por filas esconde no bloquearía nada.
	const ver = `SELECT set_config('jighub.bypass', $1, true)`
	var antes string
	if err := tx.QueryRow(ctx, `SELECT coalesce(current_setting('jighub.bypass', true), 'off')`).Scan(&antes); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, ver, "on"); err != nil {
		return nil, err
	}
	// Siempre por id.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM projects WHERE jigd_project = ANY($1) ORDER BY id FOR SHARE NOWAIT`, proyectos); err != nil {
		return nil, err
	}
	// Sentencia aparte: ve lo confirmado hasta tener el cerrojo.
	rows, err := tx.Query(ctx, `SELECT jigd FROM jigd_cortes WHERE jigd = ANY($1) AND (sub IS NULL OR sub = $4) AND NOT pg_visible_in_snapshot(xid, $2::text::pg_snapshot)
		UNION SELECT '*' FROM jigd_cortes WHERE $3 AND todos AND NOT pg_visible_in_snapshot(xid, $2::text::pg_snapshot)`, proyectos, foto, todos, sub)
	if err != nil {
		return nil, err
	}
	cerrados, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(cerrados) > 0 {
		return cerrados, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO jigd_emitidos (sub, jti, proyectos, todos, vence) VALUES ($1, $2, $3, $4, $5)`,
		sub, jti, proyectos, todos, vence); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, ver, antes); err != nil {
		return nil, err
	}
	return nil, tx.Commit(ctx)
}

// A quién alcanzan enteros esos apuntes: el nombre ya puesto sin proyecto, o la gente del equipo (con sus subequipos) o de la organización y los
// agentes de los que responden, o quien tiene vigente un token que lleva el proyecto que se cierra. Esto último se mira al
// mandar el corte, ya confirmado el cambio. Un token con `all:` solo cuenta si el apunte lo pide.
const alcanzados = `
WITH RECURSIVE lote AS (SELECT sub, equipo, organizacion, jigd, todos, solo_agentes, antes FROM jigd_cortes WHERE id = ANY($1)),
equipos AS (
	SELECT equipo AS id, solo_agentes FROM lote WHERE equipo IS NOT NULL
	UNION SELECT t.id, e.solo_agentes FROM teams t JOIN equipos e ON t.parent_team_id = e.id
),
orgs AS (SELECT organizacion AS id, solo_agentes FROM lote WHERE organizacion IS NOT NULL),
gente AS (
	SELECT m.user_id AS id, e.solo_agentes FROM team_members m JOIN equipos e ON m.team_id = e.id
	UNION SELECT m.user_id, o.solo_agentes FROM org_members m JOIN orgs o ON m.org_id = o.id
	UNION SELECT r.user_id, o.solo_agentes FROM project_roles r JOIN orgs o ON r.org_id = o.id WHERE r.user_id IS NOT NULL
	UNION SELECT u.id, o.solo_agentes FROM users u JOIN orgs o ON u.responsible_org_id = o.id
),
a_cortar AS (
	SELECT sub, antes FROM lote WHERE sub IS NOT NULL AND jigd IS NULL
	UNION ALL SELECT u.handle, NULL FROM gente g JOIN users u ON u.id = g.id WHERE u.kind = 'agent' OR NOT g.solo_agentes
	UNION ALL SELECT u.handle, NULL FROM gente g JOIN users u ON u.responsible_user_id = g.id WHERE u.kind = 'agent' OR NOT g.solo_agentes
	UNION ALL SELECT sub, NULL FROM jigd_emitidos WHERE vence > now() - interval '1 minute' AND NOT todos
		AND proyectos && ARRAY(SELECT jigd FROM lote WHERE jigd IS NOT NULL AND sub IS NULL)
	UNION ALL SELECT sub, NULL FROM jigd_emitidos WHERE vence > now() - interval '1 minute' AND todos
		AND EXISTS (SELECT 1 FROM lote WHERE todos)
)
SELECT sub, CASE WHEN bool_and(antes IS NOT NULL) THEN max(antes) END AS antes FROM a_cortar GROUP BY sub`

// alcanzado es a quién cortar y hasta cuándo: sin Antes, lo firmado hasta ahora. Basta un motivo sin hora para que sea así.
type alcanzado struct {
	Sub   string
	Antes *time.Time
}

// Limpiar borra lo vencido, que ya nadie lee.
func (c *Cortes) Limpiar(ctx context.Context) error {
	if c.DB == nil {
		return nil
	}
	ctx = rls.Maintenance(ctx, "cortes de jigd: borrar lo vencido") // idioma: no
	if _, err := c.DB.Exec(ctx, `DELETE FROM jigd_cortes WHERE creado < now() - make_interval(secs => $1)`, caducidad.Seconds()); err != nil {
		return fmt.Errorf("tirar los cortes vencidos: %w", err) // idioma: no
	}
	if _, err := c.DB.Exec(ctx, `DELETE FROM jigd_emitidos WHERE vence < now() - interval '1 minute'`); err != nil {
		return fmt.Errorf("tirar lo firmado ya vencido: %w", err) // idioma: no
	}
	return nil
}

// Pasar manda una tanda. Lo que no llegue se queda apuntado para la siguiente.
func (c *Cortes) Pasar(ctx context.Context) error {
	_, err := c.pasar(ctx)
	return err
}

// pasar es Pasar; quedan dice que la tanda salió llena y puede haber más.
func (c *Cortes) pasar(ctx context.Context) (quedan bool, err error) {
	if c.DB == nil {
		return false, nil
	}
	ctx = rls.Maintenance(ctx, "cortes de jigd: a quién alcanza un cambio de acceso") // idioma: no
	rows, err := c.DB.Query(ctx, `SELECT id FROM jigd_cortes WHERE hecho IS NULL AND creado >= now() - make_interval(secs => $2) ORDER BY id LIMIT $1`, porPasada, caducidad.Seconds())
	if err != nil {
		return false, fmt.Errorf("leer los cortes: %w", err) // idioma: no
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return false, err
	}
	quedan = len(ids) == porPasada
	if !c.Puede(ctx) {
		return quedan, c.porQueNo()
	}
	rows, err = c.DB.Query(ctx, alcanzados, ids)
	if err != nil {
		return quedan, fmt.Errorf("sacar a quién cortar: %w", err) // idioma: no
	}
	subs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[alcanzado])
	if err != nil {
		return quedan, err
	}
	// Un apunte con nombre y proyecto corta a esa cuenta solo allí.
	rows, err = c.DB.Query(ctx, `SELECT DISTINCT sub, jigd FROM jigd_cortes WHERE id = ANY($1) AND sub IS NOT NULL AND jigd IS NOT NULL`, ids)
	if err != nil {
		return quedan, fmt.Errorf("sacar a quién cortar en un proyecto: %w", err) // idioma: no
	}
	cortes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x Corte, err error) { return x, r.Scan(&x.Sub, &x.Proyecto) })
	if err != nil {
		return quedan, err
	}
	// Quien ya se corta entero hasta ahora no necesita además el de un proyecto; uno entero con hora propia no lo cubre.
	enteros := make(map[string]bool, len(subs))
	for _, sub := range subs {
		enteros[sub.Sub] = sub.Antes == nil
	}
	cortes = slices.DeleteFunc(cortes, func(x Corte) bool { return enteros[x.Sub] })
	for _, sub := range subs {
		x := Corte{Sub: sub.Sub}
		if sub.Antes != nil {
			x.Antes = *sub.Antes
		}
		cortes = append(cortes, x)
	}
	// Barajados: uno que falle siempre no deja sin turno a los mismos.
	rand.Shuffle(len(cortes), func(i, j int) { cortes[i], cortes[j] = cortes[j], cortes[i] })
	var nombres []string
	var proyectos []*string
	var horas []*time.Time
	apunta := func(x Corte) {
		var p *string
		if x.Proyecto != "" {
			p = &x.Proyecto
		}
		var a *time.Time
		if !x.Antes.IsZero() {
			a = &x.Antes
		}
		nombres, proyectos, horas = append(nombres, x.Sub), append(proyectos, p), append(horas, a)
	}
	var fallo error
	seguidos := 0
	for i, x := range cortes {
		// Se corta lo emitido antes de ahora, no antes del apunte: un canje que leyó lo de antes de confirmarse el cambio tomó su
		// iat antes que esto. El segundo de margen, porque iat va en segundos enteros. Con hora propia, lo anterior a ella.
		llamada, listo := context.WithTimeout(ctx, plazo)
		err := Revocar(llamada, c.JigD, x)
		if errors.Is(err, ErrSinCorteFino) { // este jigd solo corta la cuenta entera
			err = Revocar(llamada, c.JigD, Corte{Sub: x.Sub, Antes: x.Antes})
		}
		listo()
		if err == nil {
			seguidos = 0
			continue
		}
		if fallo == nil {
			fallo = fmt.Errorf("cortar a %s: %w", x.Sub, err)
		}
		apunta(x)
		if seguidos++; seguidos == fallosSeguidos || ctx.Err() != nil { // jigd no está: no se insiste con el resto
			for _, resto := range cortes[i+1:] {
				apunta(resto)
			}
			break
		}
	}
	if fallo != nil {
		c.mu.Lock()
		c.puede, c.visto = false, time.Time{}
		c.mu.Unlock()
		if len(nombres) == len(cortes) {
			return quedan, fallo
		}
		// Los que entraron no se repiten (cortarían lo emitido después): quedan apuntados por nombre solo los que faltan.
		_, err = c.DB.Exec(ctx, `WITH hechos AS (UPDATE jigd_cortes SET hecho = now() WHERE id = ANY($1) RETURNING creado)
			INSERT INTO jigd_cortes (sub, jigd, antes, creado) SELECT f.s, f.p, f.a, (SELECT min(creado) FROM hechos)
			FROM unnest($2::text[], $3::text[], $4::timestamptz[]) AS f(s, p, a)`, ids, nombres, proyectos, horas)
		return quedan, errors.Join(fallo, err)
	}
	// Por id y no «hasta el último»: un apunte con id menor puede confirmarse después de leer. La fila se queda: quien firma
	// mira en ella si algo se cerró mientras calculaba.
	_, err = c.DB.Exec(ctx, `UPDATE jigd_cortes SET hecho = now() WHERE id = ANY($1)`, ids)
	return quedan, err
}
