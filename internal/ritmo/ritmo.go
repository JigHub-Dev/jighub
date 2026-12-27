// Package ritmo son los límites de peticiones por minuto que quien administra la instalación cambia sin reiniciar: la web, la
// API, /mcp y los cupos de agentes y organizaciones. Lo puesto aquí sustituye a lo de la configuración; quitarlo vuelve a ella.
// Se guarda en instance_settings (claves «ritmo:…») y cada proceso lo relee cada pocos segundos.
package ritmo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/rls"
)

// Las claves de cada límite.
const (
	Web       = "web"
	Token     = "token"
	Account   = "account"
	Anonymous = "anonymous"
	OrgAgents = "org_agents"
	Org       = "org"
	MCP       = "mcp"
)

// Lo que rige sin configuración ni cambios.
const (
	DefaultWeb   = 600
	DefaultToken = 600
	// DefaultAccount es el techo de una cuenta con todos sus agentes: un enjambre de 50 pide unas 900 por minuto (18 cada
	// uno, medido), así que queda más de seis veces de margen.
	DefaultAccount = 6000
	DefaultAnon    = 60
)

// Max es lo más que se puede poner en cualquiera.
const Max = 1_000_000

// Limit describe un límite. Min es lo menos que admite: los suelos impiden que una instalación quede sin poder entrar. Con
// Off, además, admite 0, que es «sin tope».
type Limit struct {
	Key, What string
	Min       int
	Off       bool
}

// All son los límites, en el orden en que se enseñan.
var All = []Limit{
	{Key: Web, Min: 60, What: "Peticiones por minuto a todo lo dinámico (web, API, MCP, paquetes): por dirección sin identificarse; con sesión o token, por cuenta."}, // idioma: no: terminal
	{Key: Token, Min: 30, What: "Peticiones por minuto de cada token de una persona y de cada agente suyo (API y MCP)."},                                              // idioma: no: terminal
	{Key: Account, Min: 60, What: "Techo por minuto de una persona, sumando todos sus tokens y agentes (API y MCP)."},                                                 // idioma: no: terminal
	{Key: Anonymous, Min: 1, What: "Peticiones por minuto a la API sin token, por dirección; también los intentos con un token no válido."},                           // idioma: no: terminal
	{Key: OrgAgents, Min: 30, Off: true, What: "Peticiones por minuto que comparten los agentes de cada organización; cada uno, como mucho la mitad."},                // idioma: no: terminal
	{Key: Org, Min: 60, Off: true, What: "Peticiones por minuto a la API de una organización, sumando los tokens de sus miembros."},                                   // idioma: no: terminal
	{Key: MCP, Min: 10, Off: true, What: "Tope propio de /mcp por persona (o por organización, sus agentes), dentro del cupo del token."},                             // idioma: no: terminal
}

// Find busca un límite por su clave.
func Find(key string) (Limit, bool) {
	for _, l := range All {
		if l.Key == key {
			return l, true
		}
	}
	return Limit{}, false
}

// Keys son las claves separadas por comas, para los mensajes.
func Keys() string {
	keys := make([]string, len(All))
	for i, l := range All {
		keys[i] = l.Key
	}
	return strings.Join(keys, ", ")
}

// Check dice por qué n no vale para ese límite.
func (l Limit) Check(n int) error {
	switch {
	case n == 0 && l.Off:
		return nil
	case n < l.Min || n > Max:
		zero := ""
		if l.Off {
			zero = "0 (sin tope) o " // idioma: no: terminal
		}
		return fmt.Errorf("El límite %q admite %sun número de %d a %d peticiones por minuto.", l.Key, zero, l.Min, Max) // idioma: no: terminal
	}
	return nil
}

// Configured son los valores que rigen sin nada puesto por la administración. orgAgents y org salen de la configuración del
// servidor (JIGHUB_ORG_AGENTS_PER_MINUTE y JIGHUB_API_ORG_PER_MINUTE).
func Configured(token, anonymous, orgAgents, org int) map[string]int {
	return map[string]int{Web: DefaultWeb, Token: token, Account: DefaultAccount, Anonymous: anonymous, OrgAgents: orgAgents, Org: org, MCP: 0}
}

// Status es un límite con lo configurado, lo puesto por la administración (nil: nada) y lo que rige.
type Status struct {
	Limit
	Configured, Effective int
	Override              *int
}

// Statuses cruza lo configurado con lo puesto.
func Statuses(configured, overrides map[string]int) []Status {
	out := make([]Status, 0, len(All))
	for _, l := range All {
		s := Status{Limit: l, Configured: configured[l.Key], Effective: configured[l.Key]}
		if n, ok := overrides[l.Key]; ok {
			s.Override, s.Effective = &n, n
		}
		out = append(out, s)
	}
	return out
}

const prefix = "ritmo:"

// DB es lo que se necesita de un pool o de una transacción.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Read lee lo puesto por la administración. Una fila que no se entiende o fuera de rango se ignora.
func Read(ctx context.Context, db DB) (map[string]int, error) {
	rows, err := db.Query(ctx, `SELECT key, value FROM instance_settings WHERE starts_with(key, $1)`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		l, ok := Find(strings.TrimPrefix(key, prefix))
		if n, err := strconv.Atoi(value); ok && err == nil && l.Check(n) == nil {
			out[l.Key] = n
		}
	}
	return out, rows.Err()
}

// ErrUnknown: no hay un límite con esa clave.
var ErrUnknown = errors.New("no hay un límite con esa clave") // idioma: no: terminal

// Set pone un límite. by es quien lo cambia (nil: desde el servidor).
func Set(ctx context.Context, db DB, key string, n int, by *uuid.UUID) error {
	l, ok := Find(key)
	if !ok {
		return ErrUnknown
	}
	if err := l.Check(n); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO instance_settings (key, value, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = now()`, prefix+key, strconv.Itoa(n), by)
	return err
}

// Clear quita lo puesto y vuelve a la configuración; false: no había nada.
func Clear(ctx context.Context, db DB, key string) (bool, error) {
	if _, ok := Find(key); !ok {
		return false, ErrUnknown
	}
	tag, err := db.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, prefix+key)
	return err == nil && tag.RowsAffected() > 0, err
}

// refresh es cada cuánto se relee: un cambio hecho en otro proceso o con «jighub admin» rige pasado este rato.
const refresh = 10 * time.Second

// Live es lo puesto, en memoria, para mirarlo en cada petición. Un *Live nil no cambia nada.
type Live struct {
	db   DB
	now  func() time.Time
	mu   sync.Mutex
	vals map[string]int
	next time.Time
}

// NewLive lee de db según haga falta.
func NewLive(db DB) *Live { return &Live{db: db, now: time.Now} }

// Value es lo que rige para key; configured, si la administración no puso nada.
func (l *Live) Value(key string, configured int) int {
	if l == nil {
		return configured
	}
	l.mu.Lock()
	stale := !l.now().Before(l.next)
	if stale {
		l.next = l.now().Add(refresh) // las demás peticiones siguen con lo que hay mientras esta lee
	}
	l.mu.Unlock()
	if stale {
		l.reload()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, ok := l.vals[key]; ok {
		return n
	}
	return configured
}

// reload relee; si falla, se queda lo que había.
func (l *Live) reload() {
	ctx, cancel := context.WithTimeout(rls.Maintenance(context.Background(), "límites de peticiones de la instalación"), 2*time.Second) // idioma: no: terminal
	defer cancel()
	vals, err := Read(ctx, l.db)
	if err != nil {
		slog.Error("límites de peticiones: no se pudieron leer; siguen los anteriores", "error", err)
		return
	}
	l.mu.Lock()
	l.vals = vals
	l.mu.Unlock()
}

// Overrides lee ahora lo puesto, sin caché.
func (l *Live) Overrides(ctx context.Context) (map[string]int, error) { return Read(ctx, l.db) }

// Put pone (n no nil) o quita un límite y lo aplica ya en este proceso.
func (l *Live) Put(ctx context.Context, key string, n *int, by *uuid.UUID) error {
	var err error
	if n != nil {
		err = Set(ctx, l.db, key, *n, by)
	} else {
		_, err = Clear(ctx, l.db, key)
	}
	if err != nil {
		return err
	}
	l.reload()
	return nil
}
