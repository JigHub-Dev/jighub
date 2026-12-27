package db

// Una petición pregunta quién es la sesión y qué puede una vez por cada capa que lo necesita. Aquí vive lo que ya contestó la
// base, solo mientras dura esa petición: cualquier escritura o candado hecho con su contexto lo olvida, dentro de una
// transacción no se usa y nada dura más de recuerdoVida (un flujo abierto o una espera larga son también «una petición»).

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

const (
	recuerdoVida = time.Second
	recuerdoTope = 512
)

type recuerdoKey struct{}

type recuerdo struct {
	mu    sync.Mutex
	gen   uint64 // sube con cada olvido: una lectura que se cruzó con una escritura no se guarda
	reads map[string]lectura
}

type lectura struct {
	v   any
	err error
	at  time.Time
}

// Remember devuelve el contexto de una petición que recuerda sus lecturas repetidas (Once).
func Remember(ctx context.Context) context.Context {
	return context.WithValue(ctx, recuerdoKey{}, &recuerdo{reads: map[string]lectura{}})
}

// SinAdelantar apaga las lecturas por adelantado. Solo lo enciende la prueba que compara las respuestas con y sin ellas.
var SinAdelantar atomic.Bool

// Remembering dice si lo que se pregunte con ctx queda recordado: solo entonces sirve preguntarlo por adelantado.
func Remembering(ctx context.Context) bool {
	_, inTx := TxFrom(ctx)
	return !inTx && memoria(ctx) != nil && !SinAdelantar.Load()
}

// Forgetful quita ese recuerdo: para quien vuelve a preguntar justo porque la respuesta pudo cambiar.
func Forgetful(ctx context.Context) context.Context {
	return context.WithValue(ctx, recuerdoKey{}, (*recuerdo)(nil))
}

func memoria(ctx context.Context) *recuerdo {
	m, _ := ctx.Value(recuerdoKey{}).(*recuerdo)
	return m
}

func (m *recuerdo) olvidar() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gen++
	clear(m.reads)
}

// Once contesta lo que ask ya contestó en esta petición para name y arg, y si no lo pregunta. «Sin filas» también es una
// respuesta; otro error no se guarda.
func Once[T any](ctx context.Context, name string, arg any, ask func() (T, error)) (T, error) {
	m := memoria(ctx)
	if m == nil {
		return ask()
	}
	if _, inTx := TxFrom(ctx); inTx { // lo de una transacción se lee siempre: suele ir detrás de un candado
		return ask()
	}
	b, err := json.Marshal(arg)
	if err != nil {
		return ask()
	}
	scope := rls.From(ctx)
	orgs, _ := json.Marshal(scope.Orgs()) // lo que se ve cambia la respuesta
	key := name + string(b) + string(orgs)
	if scope.Maintenance {
		key += "*"
	}
	m.mu.Lock()
	r, ok := m.reads[key]
	gen := m.gen
	m.mu.Unlock()
	if ok && time.Since(r.at) < recuerdoVida {
		v, _ := r.v.(T)
		return v, r.err
	}
	v, err := ask()
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		m.mu.Lock()
		if m.gen == gen && len(m.reads) < recuerdoTope {
			m.reads[key] = lectura{v: v, err: err, at: time.Now()}
		}
		m.mu.Unlock()
	}
	return v, err
}

// OnceList es Once para listas: cada quien recibe su copia.
func OnceList[T any](ctx context.Context, name string, arg any, ask func() ([]T, error)) ([]T, error) {
	v, err := Once(ctx, name, arg, ask)
	return slices.Clone(v), err
}

// funcionesQueEscriben son las funciones SQL que cambian filas y se llaman desde un SELECT (una prueba las coteja con las
// migraciones).
var funcionesQueEscriben = []string{
	"jighub_asentar_traspasos", "jighub_cola_tope_heredar", "jighub_cortar_agentes_de", "jighub_cortar_cuenta", "jighub_enlaces_sin_autor",
	"jighub_ficha_marcar", "jighub_galeria_contar",
	"jighub_issue_search_llenar", "jighub_issue_search_poner",
	"jighub_mover_filas", "jighub_retirada", "jighub_retirada_levantada", "jighub_revocar_emitidos_para_otros",
	"jighub_rls_aplicar", "jighub_sso_avisar_credenciales",
	"jighub_traspasar_proyecto",
}

var escribeDentro = regexp.MustCompile(`(?i)\b(insert|update|delete|merge|truncate|nextval|setval|` +
	strings.Join(funcionesQueEscriben, "|") + `)\b|pg_(try_)?advisory`)

// Lo que cambia contesta de cada sentencia se guarda: casi todas son constantes, y pasar la expresión por cada una en cada
// petición era de lo que más CPU gastaba. Como mucho cambianTope sentencias de cambianLargo bytes (las que se arman al vuelo
// no pasan de ahí); la respuesta solo depende del texto.
const (
	cambianTope  = 4096 // hay unas 3.000 en store: con menos, las que no caben pagan la expresión cada vez
	cambianLargo = 16 << 10
)

var (
	cambian  sync.Map // sql -> bool
	cambianN atomic.Int32
)

// cambia dice si una sentencia puede cambiar lo que ya se leyó. Ante la duda, sí.
func cambia(sql string) bool {
	if v, ok := cambian.Load(sql); ok {
		return v.(bool)
	}
	v := escribe(sql)
	if len(sql) <= cambianLargo && cambianN.Load() < cambianTope {
		if _, ya := cambian.LoadOrStore(sql, v); !ya {
			cambianN.Add(1)
		}
	}
	return v
}

func escribe(sql string) bool {
	for {
		sql = strings.TrimSpace(sql)
		if !strings.HasPrefix(sql, "--") {
			break
		}
		_, sql, _ = strings.Cut(sql, "\n")
	}
	first := strings.TrimLeft(sql, "( \n\t") // «(SELECT …) UNION ALL (SELECT …)» también es leer
	if i := strings.IndexAny(first, " \n\t("); i > 0 {
		first = first[:i]
	}
	switch strings.ToLower(first) {
	case "select", "with":
		return escribeDentro.MatchString(sql)
	case "set", "show":
		return false
	}
	return true
}
