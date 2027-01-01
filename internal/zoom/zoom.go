package zoom

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	// maxProyectos son los proyectos que se recuerdan a la vez; sale el que hace más que nadie mira.
	maxProyectos = 16
	// vidaMemoria es cuánto vale lo leído antes de leerlo entero otra vez (un índice rehecho, un texto purgado).
	vidaMemoria = 15 * time.Minute
)

// Compartida es la memoria del servidor: la usan la web y la API, así que cada historia se guarda una sola vez.
var Compartida Memoria

// Memoria guarda, por proyecto, lo leído del índice y lo ya agrupado: al entrar cambios solo se leen los nuevos. El valor cero
// vale y se usa desde varias peticiones a la vez. No guarda nada de quien mira.
type Memoria struct {
	mu sync.Mutex
	m  map[string]*proyecto
}

type proyecto struct {
	mu      sync.Mutex
	usado   time.Time // con Memoria.mu
	cargado time.Time
	cambios []cambio // del más antiguo al más nuevo
	hasta   uint64   // hasta qué @N está leído
	textos  map[string]string

	firma string // de lo que salió hecho
	hecho *Historia
}

// cambio es lo que se guarda de un @N, con el texto ya tapado.
type cambio struct {
	tx      uint64
	at      time.Time
	persona string
	agente  string // la raíz del nombre: sin la persona y sin lo que cuelga de ella
	lider   bool   // lo entró quien dirige la conversación, no un subagente
	tarea   string // "" si no dice nada
	titulo  string // el del mensaje, solo si no hay tarea
	rutas   []string
	partes  []string // las partes del código que tocan sus rutas
}

func (c *cambio) tocar(rutas []string) { c.rutas, c.partes = rutas, partesDe(rutas) }

// version es una versión publicada de principal.
type version struct {
	tx          uint64
	tag, titulo string
}

// Historia agrupa el tronco principal de p hasta el @N hasta. orgSlug es el de su organización. Quien llama ya comprobó que
// quien mira puede ver el código de p y puso al día el índice; el contexto lleva el alcance de la organización.
func (m *Memoria) Historia(ctx context.Context, q store.Querier, orgSlug string, p store.Project, hasta uint64) (*Historia, error) {
	pr := m.proyecto(jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs))
	var (
		estado     store.TrunkIndexState
		versiones  []store.ListReleaseHeadsRow
		revertidos []*int64
		conIssue   []int64
		titulos    []store.ZoomTitulosRow
	)
	desde, hi := int64(0), int64(hasta)
	lecturas := []func(context.Context) error{
		func(ctx context.Context) (err error) {
			if estado, err = q.GetIndexState(ctx, p.ID); errors.Is(err, pgx.ErrNoRows) { // sin índice aún: no hay historia
				err = nil
			}
			return
		},
		func(ctx context.Context) (err error) {
			versiones, err = q.ListReleaseHeads(ctx, store.ListReleaseHeadsParams{ProjectID: p.ID})
			return
		},
		func(ctx context.Context) (err error) {
			titulos, err = q.ZoomTitulos(ctx, p.ID)
			return
		},
		func(ctx context.Context) (err error) {
			revertidos, err = q.RevertedInRange(ctx, store.RevertedInRangeParams{ProjectID: p.ID, OfTx: &desde, OfTx_2: &hi})
			return
		},
	}
	if !p.IssuesOff {
		lecturas = append(lecturas, func(ctx context.Context) (err error) {
			conIssue, err = q.ZoomTxConIssue(ctx, store.ZoomTxConIssueParams{ProjectID: p.ID, Tx: hi})
			return
		})
	}
	if err := db.Juntas(ctx, lecturas...); err != nil {
		return nil, fmt.Errorf("zoom: %w", err)
	}
	hasta = min(hasta, uint64(max(estado.TouchTip, 0)), uint64(max(estado.IndexedTip, 0)))

	// Los pedidos cambian sin que entre nada (un título, un padre), así que se leen en cada visita; sin enlaces no cuesta.
	pedidos, err := pedidosDe(ctx, q, orgSlug, p, conIssue)
	if err != nil {
		return nil, err
	}

	pr.mu.Lock()
	defer pr.mu.Unlock()
	if err := pr.alDia(ctx, q, p.ID, hasta); err != nil {
		return nil, err
	}
	var vs []version
	for _, v := range versiones {
		if v.Trunk == "principal" && !v.WithdrawnAt.Valid && uint64(v.Tx) <= hasta {
			vs = append(vs, version{uint64(v.Tx), v.Tag, limpio(v.Title)})
		}
	}
	slices.SortFunc(vs, func(a, b version) int { return int(a.tx) - int(b.tx) })
	deshechos := map[uint64]bool{}
	for _, tx := range revertidos {
		if tx != nil {
			deshechos[uint64(*tx)] = true
		}
	}

	var f strings.Builder
	fmt.Fprint(&f, hasta, vs, slices.Sorted(maps.Keys(deshechos)))
	for _, tx := range conIssue {
		if r, ok := pedidos[uint64(tx)]; ok {
			f.WriteString(strconv.FormatInt(tx, 10) + "=" + strconv.Itoa(r.issue) + r.titulo + ";")
		}
	}
	guardados := guardadosDe(titulos)
	for _, g := range guardados {
		fmt.Fprint(&f, "t", g.desde, "/", g.version, g.t.At.UnixNano(), ";")
	}
	if pr.hecho != nil && pr.firma == f.String() {
		return pr.hecho, nil
	}
	n, _ := slices.BinarySearchFunc(pr.cambios, hasta+1, func(c cambio, tx uint64) int { return int(c.tx) - int(tx) })
	h := agrupar(p.Slug, pr.cambios[:n], vs, pedidos, deshechos, guardados)
	h.Hasta = hasta
	if hasta == pr.hasta { // mirar un @N anterior no desaloja lo de la punta
		pr.hecho, pr.firma = h, f.String()
	}
	return h, nil
}

func (m *Memoria) proyecto(clave string) *proyecto {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]*proyecto{}
	}
	pr := m.m[clave]
	if pr == nil {
		if len(m.m) >= maxProyectos {
			vieja := ""
			for k, v := range m.m {
				if vieja == "" || v.usado.Before(m.m[vieja].usado) {
					vieja = k
				}
			}
			delete(m.m, vieja)
		}
		pr = &proyecto{}
		m.m[clave] = pr
	}
	pr.usado = time.Now()
	return pr
}

// alDia lee lo que falta hasta el @N hasta. Lo nuevo se pide desde el último leído, incluido: si ya no es el mismo, la
// historia se reescribió (se restauró jig y entraron otros) y se lee todo otra vez.
func (pr *proyecto) alDia(ctx context.Context, q store.Querier, id uuid.UUID, hasta uint64) error {
	if time.Since(pr.cargado) > vidaMemoria {
		pr.cambios, pr.hasta, pr.textos, pr.hecho = nil, 0, nil, nil
	}
	if hasta <= pr.hasta {
		return nil
	}
	desde := int64(0)
	if n := len(pr.cambios); n > 0 {
		desde = int64(pr.cambios[n-1].tx) - 1
	}
	var filas []store.ZoomCambiosRow
	var rutas []store.ZoomRutasRow
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			filas, err = q.ZoomCambios(ctx, store.ZoomCambiosParams{ProjectID: id, AfterTx: desde, Tx: int64(hasta)})
			return
		},
		func(ctx context.Context) (err error) {
			rutas, err = q.ZoomRutas(ctx, store.ZoomRutasParams{ProjectID: id, AfterTx: desde, Tx: int64(hasta)})
			return
		},
	)
	if err != nil {
		return fmt.Errorf("zoom: %w", err)
	}
	if n := len(pr.cambios); n > 0 {
		ultimo := pr.cambios[n-1]
		if len(filas) == 0 || uint64(filas[0].Tx) != ultimo.tx || !filas[0].LandedAt.Time.Equal(ultimo.at) {
			pr.cambios, pr.hasta, pr.textos, pr.hecho = nil, 0, nil, nil
			return pr.alDia(ctx, q, id, hasta)
		}
		filas = filas[1:]
	} else {
		pr.cargado = time.Now()
		pr.textos = map[string]string{}
	}
	porTx := map[int64][]string{}
	for _, r := range rutas {
		porTx[r.Tx] = append(porTx[r.Tx], pr.uno(r.Path))
	}
	for _, r := range filas {
		persona := ""
		if r.Human != nil {
			persona = *r.Human
		}
		c := nuevoCambio(uint64(r.Tx), r.LandedAt.Time, r.Agent, persona, r.Task, r.Motive)
		c.persona, c.agente, c.tarea, c.titulo = pr.uno(c.persona), pr.uno(c.agente), pr.uno(c.tarea), pr.uno(c.titulo)
		c.tocar(porTx[r.Tx])
		pr.cambios = append(pr.cambios, c)
	}
	pr.hasta, pr.hecho = hasta, nil
	return nil
}

// uno guarda una sola copia de cada texto.
func (pr *proyecto) uno(s string) string {
	if v, ok := pr.textos[s]; ok {
		return v
	}
	pr.textos[s] = s
	return s
}

// Las tareas que no dicen qué se hizo: las que pone la API al escribir sin una y la de unir propuestas.
var (
	tareaDeAPI    = regexp.MustCompile(`^Escribir \d+ archivos? por la API$`)
	motivoDeUnion = regexp.MustCompile(`^Unir .*\(propuesta #\d+`)
)

// limpio es un texto como sale de aquí, sea quien sea quien mire: con las claves tapadas y sin correos.
func limpio(s string) string { return mensaje.SinCorreos(tapado.Texto(s)) }

func nuevoCambio(tx uint64, at time.Time, agente, persona, tarea, motivo string) cambio {
	resto := agente
	if persona != "" {
		resto = strings.TrimPrefix(agente, persona+"/")
	}
	raiz, _, sub := strings.Cut(resto, "/")
	c := cambio{tx: tx, at: at, persona: limpio(persona), agente: limpio(raiz), lider: !sub}
	if !tareaDeAPI.MatchString(tarea) && !motivoDeUnion.MatchString(motivo) {
		c.tarea = strings.TrimSpace(limpio(tarea))
	}
	if c.tarea == "" {
		c.titulo = mensaje.Titulo(tapado.Texto(motivo))
	}
	return c
}

type pedido struct {
	issue  int
	titulo string
}

// pedidosDe dice de qué pedido (issue con sus sub-issues) es cada @N de los que nombran un issue, con las reglas de siempre
// (issues.RequestsOf). Solo mira este proyecto: un issue padre de otro no sale.
func pedidosDe(ctx context.Context, q store.Querier, orgSlug string, p store.Project, txs []int64) (map[uint64]pedido, error) {
	out := map[uint64]pedido{}
	if len(txs) == 0 || p.IssuesOff {
		return out, nil
	}
	leo := map[uuid.UUID]issues.Readable{p.ID: {Project: conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: orgSlug, Slug: p.Slug}}}
	cosas := make([]issues.About, len(txs))
	for i, tx := range txs {
		cosas[i] = issues.About{Project: p.ID, Change: uint64(tx)}
	}
	refs, err := issues.RequestsOf(ctx, q, leo, cosas)
	if err != nil {
		return nil, fmt.Errorf("zoom: %w", err)
	}
	for i, r := range refs {
		if r != nil && r.Issue > 0 && r.ProjectID == p.ID {
			out[uint64(txs[i])] = pedido{r.Issue, limpio(r.Title)}
		}
	}
	return out, nil
}

// Capitulo es el de ese identificador. «c<n>» vale aunque ya no empiece en @n ningún capítulo: se da el que lo contiene, así
// que una dirección compartida no se rompe.
func (h *Historia) Capitulo(id string) (Capitulo, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "c"), 10, 64)
	if err != nil || !strings.HasPrefix(id, "c") {
		return Capitulo{}, false
	}
	for _, c := range h.Capitulos {
		if n >= c.Desde && n <= c.Hasta {
			return c, true
		}
	}
	return Capitulo{}, false
}

// Grupo es el de ese identificador dentro del capítulo.
func (c Capitulo) Grupo(id string) (Grupo, bool) {
	i := slices.IndexFunc(c.Grupos, func(g Grupo) bool { return g.ID == id })
	if i < 0 {
		return Grupo{}, false
	}
	return c.Grupos[i], true
}
