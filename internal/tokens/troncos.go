package tokens

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// La puerta de entrada por tronco (puerta.go cierra el proyecto entero). La usan los agentes limitados a unos troncos, la
// congelación de un tronco y la de todo el proyecto que deja las propuestas. Hacia jigd se frena dando `land:<tronco>` de los que quedan en vez de `land`, y por eso tampoco sale
// `all:land`. El intercambio nunca da `trunk` ni `admin` (scopeOps), que dejarían escribir en otro tronco. Lo que entra por
// jighub se comprueba en el cliente de jigd (TroncoCerrado).

// Topes.
const (
	// MaxTrunkScopes es cuántos `land:<tronco>` de un proyecto van como mucho en un token: con 64 caracteres por nombre, unos 3 KB
	// de los 8 que admite jigd. Los que sobran no se emiten (es menos permiso, nunca más).
	MaxTrunkScopes = 32
	// MaxAgentTrunks es en cuántos troncos, como mucho, se puede dejar entrar a un agente limitado.
	MaxAgentTrunks = 20
)

// Troncos es lo que una regla deja escribir en un proyecto.
type Troncos struct {
	Solo  []string // si no es nil, solo en estos (vacío: en ninguno)
	Menos []string // en estos no
	// SoloPropuestas: solo en los troncos `propuesta/...`.
	SoloPropuestas bool
	Motivo         string    // frase completa para la persona y el agente
	Hasta          time.Time // cuándo deja de regir; cero si no se sabe
	// PuertaPropia: lo que entra por jighub ya lo frena (y lo audita) quien puso la regla; aquí solo recorta el token.
	PuertaPropia bool
	// Dicho escribe Motivo en el idioma de ctx, como en Veto; nil: solo hay Motivo.
	Dicho func(context.Context) string
}

// veto es la regla como veto.
func (t Troncos) veto() Veto { return Veto{Motivo: t.Motivo, Hasta: t.Hasta, Dicho: t.Dicho} }

// Cierra dice si la regla no deja escribir en ese tronco.
func (t Troncos) Cierra(trunk string) bool {
	return t.Solo != nil && !slices.Contains(t.Solo, trunk) || slices.Contains(t.Menos, trunk) ||
		t.SoloPropuestas && !strings.HasPrefix(trunk, "propuesta/")
}

// ReglaDeTroncos devuelve nil si no se opone. No escribe: se llama en cada token. Quien puede saltarse lo suyo (un pase de una
// congelación) recibe nil.
type ReglaDeTroncos func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*Troncos, error)

const maxNombresDichos = 5

var (
	noSeSabeSiPuede = textos.CuentasTokensNoSeSabeTroncos
	noSeSabeJigd    = textos.CuentasTokensNoSeSabeJig
	noSeSabeTroncos = textos.CuentasTokensNoSeLeeTroncos
)

// ReglasDeTroncos son las reglas que hoy limitan los troncos de ese actor en ese proyecto.
func (e *Exchanger) ReglasDeTroncos(ctx context.Context, actor authz.Actor, p store.Project) ([]Troncos, error) {
	ahora := e.now()
	var out []Troncos
	for _, r := range e.Troncos {
		t, err := r(ctx, actor, p, ahora)
		if err != nil {
			slog.WarnContext(ctx, "puerta por tronco: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
			return nil, err
		}
		if t != nil {
			out = append(out, *t)
		}
	}
	return out, nil
}

// landScopes son los alcances de `land` de quien ya puede entrar en el proyecto (permisos y frenos). Sin reglas, o con un jigd
// que no entiende `land:<tronco>`, es el de siempre. Con reglas, un `land:<tronco>` por cada tronco que queda, y el Veto dice por
// qué; sin ninguno, solo el Veto. Lo que no se puede comprobar cierra: nunca acaba en `land` entero.
//
// freno es el de puertaDelToken que deja las propuestas, o nil. Con él no hay `land` entero ni con un jigd que no entienda el
// alcance por tronco: entonces no va ninguno.
func (e *Exchanger) landScopes(ctx context.Context, actor authz.Actor, p store.Project, freno *Veto) ([]string, *Veto) {
	whole := []string{scope.Project(p.JigdProject, scope.Land)}
	rules, err := e.ReglasDeTroncos(ctx, actor, p)
	if err != nil {
		return nil, vetoFijo(noSeSabeSiPuede)
	}
	if freno != nil {
		rules = append(rules, Troncos{SoloPropuestas: true, Motivo: freno.Motivo, Hasta: freno.Hasta, PuertaPropia: true, Dicho: freno.Dicho})
		if e.TrunkScope == nil {
			return nil, freno
		}
	}
	if len(rules) == 0 || e.TrunkScope == nil {
		return whole, nil
	}
	understood, err := e.TrunkScope(ctx)
	if err != nil {
		slog.WarnContext(ctx, "puerta por tronco: no se sabe si jigd entiende el alcance", "error", err)
		return nil, vetoFijo(noSeSabeJigd)
	}
	if !understood { // un jigd anterior no conoce `land:<tronco>` y negaría: se queda como antes
		if freno != nil {
			return nil, freno
		}
		return whole, nil
	}
	var names []string
	listed := false
	for _, r := range rules {
		if r.Solo == nil {
			continue
		}
		if !listed {
			names, listed = slices.Clone(r.Solo), true
			continue
		}
		names = slices.DeleteFunc(names, func(n string) bool { return !slices.Contains(r.Solo, n) })
	}
	if !listed { // solo hay troncos cerrados: hacen falta los que sí están abiertos
		if e.JigTrunks == nil {
			return nil, vetoFijo(noSeSabeTroncos)
		}
		open, err := e.JigTrunks(ctx, p.JigdProject)
		if err != nil || len(open) == 0 {
			slog.WarnContext(ctx, "puerta por tronco: no se pudo leer la lista de troncos", "proyecto", p.JigdProject, "error", err)
			return nil, vetoFijo(noSeSabeTroncos)
		}
		names = slices.Clone(open)
	}
	// Primero `principal`, después los demás y al final los de las propuestas: si sobran, salen esos.
	rank := func(n string) int {
		switch {
		case n == "principal":
			return 0
		case strings.HasPrefix(n, "propuesta/"):
			return 2
		}
		return 1
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	names = slices.Compact(names)
	var out, unnamed []string
	extra := 0
	for _, n := range names {
		switch {
		case slices.ContainsFunc(rules, func(r Troncos) bool { return r.Cierra(n) }):
		case !scope.ValidTrunk(n):
			unnamed = append(unnamed, n)
		case len(out) == MaxTrunkScopes:
			extra++
		default:
			out = append(out, scope.LandTrunk(p.JigdProject, n))
		}
	}
	v := juntar(rules)
	if len(unnamed) > 0 {
		shown := unnamed[:min(len(unnamed), maxNombresDichos)]
		v.add(func(ctx context.Context) string { return textos.CuentasTokensFueraPorNombre.T(ctx, shown) })
	}
	if extra > 0 {
		v.add(func(ctx context.Context) string { return textos.CuentasTokensDemasiadosTroncos.T(ctx, extra) })
	}
	return out, &v
}

// juntar es el motivo de varias reglas. Hasta es cuándo han terminado todas; cero si alguna no lo dice.
func juntar(rules []Troncos) Veto {
	var v Veto
	var said []string
	var says []Veto
	endless := false
	for _, r := range rules {
		if !slices.Contains(said, r.Motivo) {
			said = append(said, r.Motivo)
			says = append(says, r.veto())
		}
		if r.Hasta.IsZero() {
			endless = true
		} else if r.Hasta.After(v.Hasta) {
			v.Hasta = r.Hasta
		}
	}
	if endless {
		v.Hasta = time.Time{}
	}
	v.Motivo = strings.Join(said, " ")
	v.Dicho = func(ctx context.Context) string {
		out := make([]string, len(says))
		for i, one := range says {
			out[i] = one.Decir(ctx)
		}
		return strings.Join(out, " ")
	}
	return v
}

// add suma una frase al motivo, en español y en lo que se escriba en otro idioma.
func (v *Veto) add(say func(context.Context) string) {
	before := *v
	v.Motivo += say(spanish)
	v.Dicho = func(ctx context.Context) string { return before.Decir(ctx) + say(ctx) }
}

// VetoDeTronco dice por qué ese actor no puede escribir ahora en ese tronco, o nil. No mira si jigd entiende el alcance: esto es
// lo que entra por jighub.
func (e *Exchanger) VetoDeTronco(ctx context.Context, actor authz.Actor, p store.Project, trunk string) *Veto {
	rules, err := e.ReglasDeTroncos(ctx, actor, p)
	if err != nil {
		return vetoFijo(noSeSabeSiPuede)
	}
	for _, r := range rules {
		if !r.PuertaPropia && r.Cierra(trunk) {
			v := r.veto()
			return &v
		}
	}
	return nil
}

// TroncoCerrado es la pregunta del cliente de jigd antes de escribir en un tronco (jigd.Client.RequireTrunk): la frase del
// rechazo, o vacío. Sin nadie en el contexto (una tarea de jighub) no hay a quién limitar.
func (e *Exchanger) TroncoCerrado(ctx context.Context, jigdProject, trunk string) (string, error) {
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.IsAnonymous() || len(e.Troncos) == 0 {
		return "", nil
	}
	projects, err := e.q.ListProjectsByJigdName(rls.Maintenance(ctx, "saber en qué troncos puede entrar quien escribe"), jigdProject) // idioma: no: motivo para los registros
	if err != nil {
		return "", err
	}
	if len(projects) == 0 { // las reglas de la cuenta valen aunque jighub no tenga la fila
		projects = []store.Project{{JigdProject: jigdProject}}
	}
	for _, p := range projects {
		if v := e.VetoDeTronco(ctx, actor, p, trunk); v != nil {
			return v.Motivo, nil
		}
	}
	return "", nil
}

// AgentTrunksReader es lo que se lee de la base (lo cumple *store.Queries).
type AgentTrunksReader interface {
	AgentTrunksGet(ctx context.Context, agentID uuid.UUID) ([]string, error)
}

// AgentTrunks son los troncos a los que está limitado un agente, o nil si puede en todos.
func AgentTrunks(ctx context.Context, q AgentTrunksReader, agent uuid.UUID) ([]string, error) {
	names, err := q.AgentTrunksGet(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if names == nil {
		names = []string{}
	}
	return names, nil
}

// ReglaAgente limita a un agente a los troncos que dijo su responsable. A una persona no, ni aunque trabaje con el nombre de un
// agente: jighub ve su cuenta.
func ReglaAgente(q AgentTrunksReader) ReglaDeTroncos {
	return func(ctx context.Context, actor authz.Actor, _ store.Project, _ time.Time) (*Troncos, error) {
		if actor.Kind != "agent" {
			return nil, nil
		}
		names, err := unaVez(ctx, troncosDe(actor.ID), func() ([]string, error) { return AgentTrunks(ctx, q, actor.ID) })
		if err != nil || names == nil {
			return nil, err
		}
		say := func(ctx context.Context) string {
			return textos.CuentasTokensAgenteSoloEn.T(ctx, strings.Join(names, ", "))
		}
		return &Troncos{Solo: names, Motivo: say(spanish), Dicho: say}, nil
	}
}

// troncosDe es la clave de sus troncos en la memoria de una petición.
type troncosDe uuid.UUID

// ParseAgentTrunks valida lo que escribió una persona: nombres separados por comas, espacios o líneas. Vacío es «todos» (nil).
func ParseAgentTrunks(text string) ([]string, error) {
	var out []string
	for _, n := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		if !scope.ValidTrunk(n) {
			shown := []rune(n)
			if len(shown) > 64 {
				shown = shown[:64]
			}
			name := string(shown)
			return nil, rejected(func(ctx context.Context) string { return textos.CuentasTokensTroncoMal.T(ctx, name) })
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) > MaxAgentTrunks {
		return nil, rejected(func(ctx context.Context) string { return textos.CuentasTokensTroncosMax.T(ctx, MaxAgentTrunks) })
	}
	return out, nil
}

// rejected es lo mal escrito en un campo: Error() en español y auth.Mensaje en el idioma de quien mira.
type rejected func(context.Context) string

func (r rejected) Error() string                      { return r(spanish) }
func (r rejected) Mensaje(ctx context.Context) string { return r(ctx) }
