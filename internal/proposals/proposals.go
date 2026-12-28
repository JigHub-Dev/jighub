// Package proposals son las Propuestas de jighub: un cambio de alguien que no puede hacer land, que espera revisión antes de entrar.
//
// La propuesta se guarda en jighub como un conjunto de cambios de archivos contra un `@N` (cada uno con su diff y el archivo
// entero): es lo que se ve, se comenta y se comprueba contra la punta. Además vive en un tronco corto de jig, `propuesta/<n>`
// (troncos.go): cada versión es un `land` en él con la autoría delegada de P3.1 (`act_as`), y unir es injertarlo en `principal`
// con `graft --squash`. Si no puede tener tronco (cupo de troncos lleno, o una zona protegida retiene la versión en él), se une
// con un `land` en principal que lleva los archivos dentro. jighub no abre carpetas de trabajo: jig une en el servidor.
package proposals

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/unicode/norm"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/trunks"
	"jighub/internal/udiff"
)

// Límites de una propuesta (P3 §5: cuotas contra el abuso del almacén). Los de archivos y tamaño son los de fábrica: los que
// rigen son CurrentLimits (limites.go).
const (
	MaxFiles     = 200
	MaxFileBytes = 1 << 20
	MaxTotal     = 8 << 20
	MaxTitle     = 200
	// MaxOpenAgentFallback y MaxOpenPersonFallback valen si no hay capa de comunidad conectada.
	MaxOpenFallback = 10
)

// Estados. «draft» no se guarda como estado: es una propuesta abierta con la casilla de borrador (`Proposal.Draft`); solo es el
// estado que se muestra (`Proposal.Visible`) y el que acepta la API en `state`.
const (
	StateOpen   = "open"
	StateMerged = "merged"
	StateClosed = "closed"
	StateDraft  = "draft"
)

// Jig es lo que Propuestas necesita de jigd. *jigd.Client lo cumple; las pruebas ponen uno falso.
type Jig interface {
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error) // rutas.go
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	DiffAll(ctx context.Context, project string, tx any) (jigd.Diff, error) // rango de un tronco corto (merge.go)
	Land(ctx context.Context, in jigd.LandInput) (jigd.Landed, error)
	Approval(ctx context.Context, project, id string) (jigd.Approval, error)

	// Troncos cortos (P1) y autoría delegada (P3.1): troncos.go.
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	TrunkCreate(ctx context.Context, project string, in jigd.TrunkCreateInput) error
	TrunkClose(ctx context.Context, project string, in jigd.TrunkCloseInput) error
	CloseRetiredTrunk(ctx context.Context, project string, in jigd.TrunkCloseInput) error
	Graft(ctx context.Context, in jigd.GraftInput) (jigd.Grafted, error)

	// Ensayo del injerto antes de unir y modo de red (ensayo.go).
	GraftRehearsal(ctx context.Context, in jigd.GraftInput) (jigd.Rehearsal, error)
	ActAsAllowed(ctx context.Context, project string) (bool, error)
	VerifyStatus(ctx context.Context, project string) (jigd.VerifyStatus, error)
}

var _ Jig = (*jigd.Client)(nil)

// Service es el servicio de propuestas.
type Service struct {
	pool      *pgxpool.Pool
	q         store.Querier
	jig       Jig
	conv      *conv.Service
	trunks    *trunks.Service
	community *community.Service // opcional: cupos, bloqueos y reputación
	labels    *labels.Service    // opcional: filtrar la lista por etiqueta
	access    Access             // permisos, para reabrir (reabrir.go)
	hub       *notify.Hub        // opcional: avisos
	now       func() time.Time
	short     shortState   // troncos cortos de las propuestas (troncos.go)
	auto      autoWiring   // «Unir cuando pase» (automerge.go)
	restacks  RestackQueue // poner al día las cadenas (puesta_al_dia.go)
	backports LaterQueue   // llevar al unirse (luego.go)
	// OnOpened, si está, avisa de que la propuesta quedó abierta y lista (al abrirla, marcarla lista o reabrirla).
	OnOpened func(ctx context.Context, p store.Project, number int)
	// Explain, si está, dice a quien lo intenta por qué no queda sitio: cuánto ocupa el dueño y qué pesa (espacio.Explain).
	Explain func(ctx context.Context, org, viewer uuid.UUID) string
	// Space, si está, es el tope de espacio: el contenido de cada versión cuenta en el de quien la sube (espacio.go).
	Space Space
	// Brake, si está, frena a un agente que llegó a su presupuesto de tokens: ni propone ni sube versiones ni reabre.
	Brake func(ctx context.Context, project uuid.UUID, agent *uuid.UUID) error
}

func (s *Service) braked(ctx context.Context, p store.Project, account uuid.UUID, kind string) error {
	if s.Brake == nil || kind != "agent" {
		return nil
	}
	return s.Brake(ctx, p.ID, &account)
}

// noRoom es el rechazo completo cuando jig no deja entrar porque no cabe. nil: el error es de otra cosa o no hay más que decir.
func (s *Service) noRoom(ctx context.Context, err error, org, viewer uuid.UUID) error {
	var je *jigd.Error
	if s.Explain == nil || !errors.As(err, &je) || je.Code != "QuotaExceeded" {
		return nil
	}
	why := s.Explain(idioma.Con(ctx, "es"), org, viewer)
	if why == "" {
		return nil
	}
	return &Error{Msg: textos.RevisionPropuestasNoEntro.T(idioma.Con(ctx, "es"), why), Dicho: func(c context.Context) string {
		return textos.RevisionPropuestasNoEntro.T(c, s.Explain(c, org, viewer))
	}}
}

// New crea el servicio. community, hub y trunks pueden ser nil (se omite lo que dependa de ellos).
func New(pool *pgxpool.Pool, q store.Querier, jig Jig, cs *conv.Service, tr *trunks.Service) *Service {
	return &Service{pool: pool, q: q, jig: jig, conv: cs, trunks: tr, now: time.Now}
}

// SetCommunity conecta cupos, bloqueos y reputación.
func (s *Service) SetCommunity(c *community.Service) { s.community = c }

// SetLabels conecta las etiquetas (para filtrar la lista por `etiqueta:`).
func (s *Service) SetLabels(l *labels.Service) { s.labels = l }

// SetHub conecta los avisos.
func (s *Service) SetHub(h *notify.Hub) { s.hub = h }

// Kind es el tipo de sujeto de conversación de una propuesta; se registra con conv.Register.
func (s *Service) Kind() conv.Kind {
	return conv.Kind{
		Guard: s.guard, // moderacion.go
		Name:  "proposal",
		Label: "propuesta",
		// Se puede seguir y silenciar (seguidores.go).
		Subscribable: true,
		MuteAll:      true,
		Ref:          func(key string) string { return "#" + key },
		Path:         func(key string) string { return "/propuestas/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			n, ok := number(key)
			if !ok {
				return false, nil
			}
			return q.ProposalExists(ctx, store.ProposalExistsParams{ProjectID: projectID, Number: n})
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			n, ok := number(key)
			if !ok {
				return ""
			}
			t, _ := q.ProposalTitle(ctx, store.ProposalTitleParams{ProjectID: projectID, Number: n})
			return t
		},
		Found: func(ctx context.Context, q store.Querier, projectID uuid.UUID, keys []string) (map[string]string, error) {
			return conv.FoundByNumber(keys, number, func(numbers []int32) (map[int32]string, error) {
				rows, err := q.ProposalTitles(ctx, store.ProposalTitlesParams{ProjectID: projectID, Numbers: numbers})
				titles := make(map[int32]string, len(rows))
				for _, r := range rows {
					titles[r.Number] = r.Title
				}
				return titles, err
			})
		},
	}
}

func number(key string) (int32, bool) {
	var n int32
	if _, err := fmt.Sscanf(key, "%d", &n); err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// Subject es el sujeto de conversación de una propuesta.
func Subject(p conv.Project, n int) conv.Subject {
	return conv.Subject{Project: p, Kind: "proposal", Key: fmt.Sprint(n)}
}

// ---------- tipos ----------

// Person es quien propone o quien une.
type Person struct {
	Kind    string // user | agent
	ID      uuid.UUID
	Handle  string
	Display string
}

// Proposal es una propuesta, con lo de su versión actual.
type Proposal struct {
	ID     uuid.UUID
	Number int
	Title  string
	State  string
	Trunk  string
	Rev    int
	BaseTx uint64
	Author Person
	Source *Source
	// Below es la propuesta del mismo proyecto sobre la que está hecha (0: sobre el tronco) y BelowRev la versión de aquella
	// contra la que se calculó la actual (cadena.go).
	Below, BelowRev int
	project         uuid.UUID
	// MilestoneID es su hito (uuid.Nil: ninguno); lo pone internal/issues/hito_propuesta.go.
	MilestoneID uuid.UUID
	// SourceGone: traía un cambio de otro proyecto que ya se borró (entonces Source es nil).
	SourceGone bool
	// AlreadyOpen: solo en lo que devuelve Create: ya estaba abierta y no se abrió otra (repetida.go).
	AlreadyOpen bool
	// SplitPart: es una parte de una repartida y Source es el rango entero, no solo lo suyo (repartir.go).
	SplitPart bool
	CreatedAt time.Time
	UpdatedAt time.Time

	Files, Added, Removed int

	MergedTx   uint64
	MergedBy   string
	MergedAt   time.Time
	Authorship string // delegated

	ClosedBy    string
	CloseReason string
	ClosedAt    time.Time
	ChecksOK    string // quién aprobó correr las pruebas de la versión actual (vacío = nadie)

	// Draft: se subió como borrador y todavía no está lista para revisión (no se une ni avisa a quienes aprueban).
	Draft bool
	// PendingApproval es el id de la aprobación de zona (`A3`) que retiene el land de «Unir»; PendingBy es quien pulsó «Unir».
	PendingApproval string
	PendingBy       string
	PendingAt       time.Time
	// ZoneBySuggester: quien aprobó esa zona por haber sugerido y no haber nadie más (excepcion.go).
	ZoneBySuggester *uuid.UUID
	// MergedBySuggester: de una unida, quienes tenían al unirla un visto bueno por la excepción.
	MergedBySuggester []uuid.UUID

	// Puesta al día de la cadena que no se pudo hacer: para qué versión de la de abajo y por qué (puesta_al_dia.go); cuántas
	// veces se intentó así y cuándo toca volver a probar (cero: ya no).
	restackFor, restackWhy string
	restackTries           int
	restackAgain           time.Time

	Comments   int       // comentarios (solo en las listas)
	ActivityAt time.Time // última actividad: el último comentario o cambio (solo en las listas)
}

// Visible es el estado que se muestra: «draft» para una abierta que es borrador, si no el estado guardado.
func (p Proposal) Visible() string {
	if p.State == StateOpen && p.Draft {
		return StateDraft
	}
	return p.State
}

// Source es el origen de una propuesta entre proyectos: un rango de @N de un tronco de otro proyecto (por ejemplo, un derivado).
type Source struct {
	ProjectID uuid.UUID
	Trunk     string // "" es `principal`
	From, To  uint64
}

// Change es un archivo de una versión de la propuesta.
type Change struct {
	Path, OldPath, Op  string
	Executable, Binary bool
	Added, Removed     int
	Diff               string
	DiffOmitted        bool // hay diff pero no se cargó (Files)
	Size               int64
	BaseHash, NewHash  string
	// Purged: quien pagaba la copia la borró (liberar.go) y Diff se rearma desde el tronco (purgadas.go). Missing dice por qué
	// no se pudo; Shifted, que lo rearmado es lo que entró en @N y no el diff que se revisó.
	Purged, Shifted bool
	Missing         string
	missing         func(context.Context) string // Missing en el idioma de quien lo lee (MissingIn)
	content         []byte                       // el archivo entero como quedaría (nil si se borra); solo en ListFull
	reused          bool                         // quien paga ya paga este archivo idéntico (markReused)
}

// MissingIn es Missing en el idioma de ctx.
func (c Change) MissingIn(ctx context.Context) string {
	if c.missing == nil || idioma.Actual(ctx) == idioma.ES {
		return c.Missing
	}
	return c.missing(ctx)
}

// Revision es una versión subida de la propuesta.
type Revision struct {
	Rev                   int
	BaseTx                uint64
	By, Note              string
	Files, Added, Removed int
	At                    time.Time
	Source                uuid.UUID // el proyecto del que la trajo (Nil: escrita aquí, o ese proyecto se borró)
}

// FileInput es un archivo entero que sube quien propone; Delete borra la ruta.
type FileInput struct {
	Path       string
	Content    []byte
	Delete     bool
	Executable bool
	// SetMode: si el contenido es el que ya había, Executable es exactamente el permiso que se quiere, también para quitarlo
	// (Change.ModeOnly). Sin ella, el que ya es ejecutable lo sigue siendo.
	SetMode bool
}

// ModeOnly dice que el cambio guardado es solo del permiso de ejecución, y Executable el que se quiere. Ningún otro «modify» se
// guarda con el mismo contenido que su base, así que no hace falta apuntarlo aparte.
func (c Change) ModeOnly() bool {
	return c.Op == "modify" && c.NewHash != "" && c.NewHash == c.BaseHash
}

// ModeNote es lo que se enseña de un cambio así (la API, en español; la web, ModeNoteText).
func ModeNote(executable bool) string { return ModeNoteText(executable).En(idioma.ES) }

// ModeNoteText es ModeNote en los dos idiomas.
func ModeNoteText(executable bool) idioma.Texto {
	if executable {
		return textos.RevisionPropuestasPasaAEjecutable
	}
	return textos.RevisionPropuestasDejaDeSerEjecutable
}

// Input es lo que sube quien propone: archivos enteros o un parche (uno solo de los dos), contra un @N (0 = la punta).
type Input struct {
	Title  string
	Body   string
	BaseTx uint64
	Files  []FileInput
	Patch  string
	Source *SourceInput
	Note   string // para las revisiones: qué cambió
	On     int    // solo al crear: abrirla sobre esa propuesta del mismo proyecto, que aún no entró (cadena.go)
	Draft  bool   // solo al crear: subirla como borrador
	// KeepsBody: en una versión nueva, quien llama guarda además Body como descripción.
	KeepsBody bool
	// RequireBase: lo sube desde fuera una persona o un agente. Sin BaseTx, Files no puede cambiar ni borrar lo que ya existe en
	// la punta: lo pisaría sin haberlo visto.
	RequireBase bool
	// FromEditor: en una versión nueva, Files sale del formulario que solo enseña parte de la anterior; el resto se conserva.
	FromEditor bool
	// KeepRest: en una versión nueva, lo que no venga en Files se conserva como queda sobre la punta.
	KeepRest bool
	// AllowSecrets son las rutas de Patch o de Source que quien sube confirmó sin claves (freno de claves, sugerencia_claves.go).
	AllowSecrets []string
	// unbraked: Files llega de fuera sin que nadie le haya pasado el freno de claves (Import).
	unbraked bool
	// Applying: el parche se va a aplicar (quizá al tronco, sin propuesta); solo cambia lo que se le dice a la persona.
	Applying bool

	released     bool       // solo al crear: sale de la cola de primera contribución, aprobada por una persona (retenidas.go)
	keep         *kept      // en una revisión desde un derivado: lo escrito en la propuesta que hay que conservar (conservar.go)
	under        []Proposal // las de debajo sin entrar, sobre las que se calcula
	onLatest     bool       // en una revisión: sobre la versión actual de la de abajo, no sobre la de antes
	unstack      bool       // en una revisión: deja de ir encima de otra
	contributors []string   // quienes pusieron algo sin firmar la versión (contribuyentes.go)
	suggesters   []string   // quienes sugirieron o editaron lo que aplica: constan aparte (excepcion.go)
	expectRev    int        // en una revisión calculada sobre otra: falla si la propuesta ya no está en esa versión
	who          *uploader  // quien la calculó ya contó la petición antes de leer (countRevision)
	keepPayer    bool       // vuelve a guardar la versión anterior: paga payerOfResave y lo idéntico no se cobra otra vez
	uncut        bool       // en una revisión: desde que se guarda, ya no la corta la petición (jigd.Uncut)
}

// Expect hace que la versión solo entre si la propuesta sigue en rev, la que tenía delante quien la sube (0: cualquiera).
func (in *Input) Expect(rev int) { in.expectRev = rev }

// SourceInput es el origen de una propuesta entre proyectos: el cambio es el rango From..To del tronco Trunk del proyecto Project.
// Cada tronco numera sus cambios aparte y su @1 es su nacimiento.
type SourceInput struct {
	Project  store.Project
	Trunk    string // "" es `principal`
	From, To uint64
	Consent  bool // quien propone sabe que se enseña lo de un derivado que no es público (origen.go)
}

// ---------- errores que se muestran tal cual ----------

// Error es un fallo con un texto que se le dice a la persona.
type Error struct {
	Msg   string
	Retry time.Duration // es un tope por tiempo: cuánto falta para que vuelva a caber (429 con Retry-After)
	// Busy: no se hizo porque jighub está ocupado; con Retry, repetirlo (503 con Retry-After).
	Busy bool
	// Forbidden: quien lo pide no puede, aunque lo pedido valga (403 en la API).
	Forbidden bool
	// Dicho es Msg en el idioma de quien lo lee (lo usa Mensaje); nil si no hay traducción.
	Dicho func(context.Context) string
}

func (e *Error) Error() string { return e.Msg }

// RetryIn es cuánto falta para que vuelva a caber (tope.RetryIn); 0 si no es un tope por tiempo.
func (e *Error) RetryIn() time.Duration { return e.Retry }

func fail(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

// badField es fail de un dato que no vale: d dice cuál y qué se admite (`error.details` en la API).
func badField(d campoerr.Dato, format string, a ...any) error {
	return campoerr.Con(fail(format, a...), d)
}

// decir es un fallo que la web dice en el idioma de quien mira. Msg queda en español, que es lo que leen la API, MCP y jh; say
// no puede usar su ctx para nada más que escoger el idioma.
func decir(say func(context.Context) string) *Error {
	return &Error{Msg: say(idioma.Con(context.Background(), "es")), Dicho: say}
}

// diTexto y sus formas con datos son decir de un texto del catálogo.
func diTexto(t idioma.Texto) *Error { return decir(t.T) }

func diTexto1[A any](t idioma.Con1[A], a A) *Error {
	return decir(func(ctx context.Context) string { return t.T(ctx, a) })
}

func diTexto2[A, B any](t idioma.Con2[A, B], a A, b B) *Error {
	return decir(func(ctx context.Context) string { return t.T(ctx, a, b) })
}

func diTexto3[A, B, C any](t idioma.Con3[A, B, C], a A, b B, c C) *Error {
	return decir(func(ctx context.Context) string { return t.T(ctx, a, b, c) })
}

// passOn repite el fallo de otro paquete: Msg es su texto y la web dice su traducción, si la tiene.
func passOn(err error) *Error {
	return &Error{Msg: err.Error(), Dicho: func(ctx context.Context) string { return Mensaje(ctx, err) }}
}

// Mensaje es lo que la web le enseña a una persona de un fallo, en el idioma de ctx. En español es err.Error().
func Mensaje(ctx context.Context, err error) string {
	if idioma.Actual(ctx) == idioma.ES {
		return err.Error()
	}
	var e *Error
	if errors.As(err, &e) && e.Dicho != nil {
		return e.Dicho(ctx)
	}
	return udiff.Mensaje(ctx, err)
}

// IsUserError dice si el fallo es del tipo que se muestra tal cual (y no un error interno).
func IsUserError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// ---------- hash y texto ----------

// ContentHash es la huella con la que se guarda el contenido de un archivo (Change.BaseHash y NewHash).
func ContentHash(b []byte) string { return hashOf(b) }

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// maxDiffTime acota las comparaciones de una sola petición.
const maxDiffTime = 10 * time.Second

// NotComparedNote es lo que se dice de un archivo cuyo diff pasó de los topes (ver udiff.Make).
const NotComparedNote = "Sin comparar línea a línea: el cambio es demasiado grande o costoso de comparar." // idioma: no (la API lo manda tal cual; la web usa el texto del catálogo)

// NotCompared dice si el cambio se guardó sin diff línea a línea: el texto cambió y no hay diff (un archivo vacío que nace o
// muere tampoco tiene diff, pero no le falta nada).
func (c Change) NotCompared() bool {
	empty := func(h string) bool { return h == "" || h == hashOf(nil) }
	noText := c.Diff == "" && !c.DiffOmitted
	if c.Purged && c.Diff == "" { // sin texto guardado: se sabe por las cifras, que se quedan
		noText = c.Added == 0 && c.Removed == 0
	}
	return !c.Binary && noText && c.BaseHash != c.NewHash && !(empty(c.BaseHash) && empty(c.NewHash))
}

func isBinary(b []byte) bool { return bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) }

// ---------- preparar los cambios ----------

// target es un archivo ya resuelto: lo que hay en la base y lo que quedaría.
type target struct {
	path, oldPath string
	op            string
	exec          bool
	base          []byte // nil si no existe en la base
	baseExists    bool
	next          []byte // nil si se borra
	modeSet       bool   // lo único que cambia es el permiso de ejecución (FileInput.SetMode)
}

// needsBase rechaza los archivos enteros que pisarían algo del tronco sin decir de qué @N parten.
func needsBase(ts []target) error {
	for _, t := range ts {
		if t.baseExists {
			return campoerr.Con(diTexto1(textos.RevisionPropuestasFaltaBaseTx, t.path), campoerr.Dato{Field: "base_tx", Expected: "el @N del que partiste"}) // idioma: no (Expected es de la API)
		}
	}
	return nil
}

// readBase lee un archivo de la base; exists=false si no está en ese @N. Con una capa puesta (cadena.go), lo de las propuestas de
// debajo manda sobre el tronco.
func (s *Service) readBase(ctx context.Context, project string, tx uint64, path string) ([]byte, bool, bool, error) {
	if l := underlayOf(ctx, project, tx); l != nil {
		if f, ok := l.files[path]; ok {
			if f == nil {
				return nil, false, false, nil
			}
			return f.content, f.exec, true, nil
		}
	}
	b, info, err := s.jig.ReadFile(ctx, project, tx, path, int64(CurrentLimits().FileBytes))
	switch {
	case err == nil:
		return b, info.Executable, true, nil
	case jigd.IsNotFound(err):
		return nil, false, false, nil
	default:
		return nil, false, false, err
	}
}

// Prepare resuelve lo que sube una persona a la lista de cambios contra BaseTx (la punta si es 0). No guarda nada.
func (s *Service) Prepare(ctx context.Context, p store.Project, in Input) ([]Change, uint64, error) {
	ctx, release, err := reserve(ctx, inputSize(in))
	if err != nil {
		return nil, 0, err
	}
	defer release()
	base := in.BaseTx
	if base == 0 {
		var lr jigd.LogResult
		err := tope.Heavy.Await(ctx, waitWeight(inputSize(in)), func() (err error) {
			lr, err = s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
			return err
		})
		if err != nil {
			return nil, 0, err
		}
		base = lr.Tip
	} else if in.Source == nil {
		// Un @N mal escrito, mayor que la punta, dejaba una propuesta que «chocaba» sin que nada hubiera cambiado.
		lr, err := s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
		if err != nil {
			return nil, 0, err
		}
		if base > lr.Tip {
			return nil, 0, campoerr.Con(diTexto2(textos.RevisionPropuestasBaseNoExiste, base, lr.Tip), campoerr.Dato{Field: "base_tx", Expected: "el @N del que partiste"}) // idioma: no (Expected es de la API)
		}
	}
	if ctx, err = s.overlay(ctx, p, in.under, base); err != nil {
		return nil, 0, err
	}
	var ts []target
	switch {
	case in.Source != nil:
		if ts, err = s.fromSource(ctx, p, base, *in.Source); err == nil {
			rule := reglaclaves.For(ctx, s.jig, p.JigdProject)
			err = brakeSecrets(WithSecretsAllowed(ctx, in.AllowSecrets), rule, sourceEdits(rule, ts))
		}
		if err == nil && in.keep != nil { // después del freno: lo de la propuesta ya pasó por él al escribirse
			ts, err = s.keepEdits(ctx, p, base, in.keep, ts)
		}
	case strings.TrimSpace(in.Patch) != "":
		ts, err = s.fromPatch(WithSecretsAllowed(ctx, in.AllowSecrets), p, base, in.Patch)
	case len(in.Files) > 0:
		ts, err = s.fromFiles(ctx, p, base, in.Files)
		if err == nil && in.unbraked {
			rule := reglaclaves.For(ctx, s.jig, p.JigdProject)
			if brakeSecrets(ctx, rule, sourceEdits(rule, ts)) != nil { // aquí no hay quién confirme
				err = ErrImportedSecret
			}
		}
		if err == nil && in.RequireBase && in.BaseTx == 0 {
			err = needsBase(ts)
		}
	default:
		return nil, 0, campoerr.Con(diTexto(textos.RevisionPropuestasNadaQueSubir), campoerr.Dato{Field: "files", Expected: "files o patch"}) // idioma: no (Expected es de la API)
	}
	if err != nil {
		return nil, 0, err
	}
	lim := CurrentLimits()
	if len(ts) > 2*lim.Files { // un renombre son dos
		return nil, 0, tooManyFiles(len(ts))
	}
	var changes []Change
	total, stored := 0, int64(0)
	seen := map[string]bool{}
	// El tiempo de comparar es de la propuesta entera: pasado, los archivos que faltan se guardan sin diff línea a línea.
	diffCtx, cancel := context.WithTimeout(ctx, maxDiffTime)
	defer cancel()
	for _, t := range ts {
		if seen[t.path] {
			return nil, 0, campoerr.Con(diTexto1(textos.RevisionPropuestasRutaRepetida, t.path), campoerr.Dato{Field: "files", Expected: "cada ruta una vez"}) // idioma: no (Expected es de la API)
		}
		seen[t.path] = true
		c := Change{Path: t.path, OldPath: t.oldPath, Op: t.op, Executable: t.exec}
		if t.next != nil {
			c.Size = int64(len(t.next))
			c.NewHash = hashOf(t.next)
			total += len(t.next)
			c.content = t.next
		}
		if t.baseExists {
			c.BaseHash = hashOf(t.base)
		}
		if c.NewHash == c.BaseHash && t.op == "modify" && !t.modeSet {
			continue // no cambia nada
		}
		if t.next != nil && len(t.next) > lim.FileBytes {
			return nil, 0, campoerr.Con(decir(func(c context.Context) string { return fileTooBigIn(c, t.path, int64(len(t.next))) }),
				campoerr.Dato{Field: "files", Expected: "bytes por archivo", Max: lim.FileBytes}) // idioma: no (Expected es de la API)
		}
		bin := (t.next != nil && isBinary(t.next)) || (t.baseExists && isBinary(t.base))
		c.Binary = bin
		if !bin {
			d := udiff.Make(diffCtx, string(t.base), string(t.next))
			if d.Busy {
				return nil, 0, diTexto(textos.RevisionPropuestasDemasiadasComparaciones)
			}
			c.Diff, c.Added, c.Removed = d.Text, d.Added, d.Removed
		}
		if stored += storedBytes([]Change{c}); stored > maxStored() {
			return nil, 0, campoerr.Con(diTexto2(textos.RevisionPropuestasVersionDemasiadoGrande, size(maxStored()), size(stored-maxStored())), campoerr.Dato{Field: "files", Expected: "bytes entre archivos y diffs", Max: int(maxStored())}) // idioma: no (Expected es de la API)
		}
		if !bin && t.next != nil && hasClashMarks(t.next) && !hasClashMarks(t.base) {
			return nil, 0, campoerr.Con(diTexto1(textos.RevisionUnionQuedanMarcas, t.path), campoerr.Dato{Field: "files", Expected: "sin las marcas del choque"}) // idioma: no (Expected es de la API)
		}
		changes = append(changes, c)
	}
	if len(changes) == 0 && in.Applying {
		return nil, 0, diTexto1(textos.RevisionPropuestasParcheNoCambia, base)
	}
	if len(changes) == 0 {
		return nil, 0, diTexto1(textos.RevisionPropuestasPropuestaNoCambia, base)
	}
	if len(changes) > lim.Files {
		return nil, 0, tooManyFiles(len(changes))
	}
	if total > lim.Total {
		return nil, 0, campoerr.Con(diTexto3(textos.RevisionPropuestasTotalDemasiadoGrande, size(int64(lim.Total)), size(int64(total)), size(int64(total-lim.Total))), campoerr.Dato{Field: "files", Expected: "bytes en total", Max: lim.Total}) // idioma: no (Expected es de la API)
	}
	loaded := inputSize(in) + changesLoaded(changes)
	for _, t := range ts {
		loaded += len(t.base)
	}
	lead := textos.RevisionPropuestasNoSePuedeProponer
	if in.Applying {
		lead = textos.RevisionPropuestasNoSePuedeAplicar
	}
	if err := s.refusePaths(ctx, lead.En(idioma.ES), p.JigdProject, base, changes, loaded); err != nil {
		return nil, 0, err
	}
	return changes, base, nil
}

func (s *Service) fromFiles(ctx context.Context, p store.Project, base uint64, files []FileInput) ([]target, error) {
	// Antes de leer nada de jigd: cada archivo es una lectura.
	if len(files) > 2*CurrentLimits().Files {
		return nil, tooManyFiles(len(files))
	}
	var out []target
	var read budget
	sent := 0
	for _, f := range files {
		sent += len(f.Content)
	}
	for _, f := range files {
		f.Path = norm.NFC.String(f.Path) // como las guarda jig: en NFD no se encontraría el archivo que ya existe
		if err := udiff.ValidPath(f.Path); err != nil {
			return nil, passOn(err)
		}
		cur, exec, exists, err := s.readHolding(ctx, sent+read.held, p.JigdProject, base, f.Path)
		if err != nil {
			return nil, err
		}
		t := target{path: f.Path, base: cur, baseExists: exists, exec: f.Executable || exec}
		if f.SetMode && exists && !f.Delete && bytes.Equal(cur, f.Content) {
			t.exec, t.modeSet = f.Executable, f.Executable != exec
		}
		switch {
		case f.Delete && !exists:
			continue
		case f.Delete:
			t.op = "delete"
		case !exists:
			t.op, t.next = "add", append([]byte{}, f.Content...)
		default:
			t.op, t.next = "modify", append([]byte{}, f.Content...)
		}
		if err := read.add(t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *Service) fromPatch(ctx context.Context, p store.Project, base uint64, patch string) ([]target, error) {
	fps, err := udiff.ParsePatch(patch)
	if err != nil {
		return nil, campoerr.Con(decir(func(c context.Context) string { return textos.RevisionPropuestasParcheIlegible.T(c, Mensaje(c, err)) }), campoerr.Dato{Field: "patch", Expected: "un diff unificado"}) // idioma: no (Expected es de la API)
	}
	if len(fps) > CurrentLimits().Files {
		return nil, tooManyFiles(len(fps))
	}
	var out []target
	var edits []SecretEdit
	var read budget
	rule := reglaclaves.For(ctx, s.jig, p.JigdProject)
	leaves := map[string]bool{} // lo que el parche quita o mueve: su sitio queda libre
	for _, fp := range fps {
		switch fp.Op {
		case "delete":
			leaves[norm.NFC.String(fp.Path)] = true
		case "rename":
			leaves[norm.NFC.String(fp.OldPath)] = true
		}
	}
	for _, fp := range fps {
		fp.Path, fp.OldPath = norm.NFC.String(fp.Path), norm.NFC.String(fp.OldPath)
		if fp.Binary {
			return nil, campoerr.Con(diTexto1(textos.RevisionPropuestasParcheBinario, fp.Path), campoerr.Dato{Field: "patch", Expected: "solo archivos de texto; los binarios van en files"}) // idioma: no (Expected es de la API)
		}
		src := fp.Path
		if fp.Op == "rename" {
			src = fp.OldPath
		}
		cur, exec, exists, err := s.readHolding(ctx, len(patch)+read.held, p.JigdProject, base, src)
		if err != nil {
			return nil, err
		}
		t := target{path: fp.Path, base: cur, baseExists: exists, exec: exec || strings.HasSuffix(fp.Mode, "755")}
		switch fp.Op {
		case "add":
			if exists {
				return nil, campoerr.Con(diTexto2(textos.RevisionPropuestasParcheCreaExistente, fp.Path, base), campoerr.Dato{Field: "patch", Expected: "un parche contra base_tx"}) // idioma: no (Expected es de la API)
			}
			next, err := udiff.Apply("", fp.Hunks)
			if err != nil {
				return nil, campoerr.Con(decir(func(c context.Context) string { return fp.Path + ": " + Mensaje(c, err) }), campoerr.Dato{Field: "patch", Expected: "un parche contra base_tx"}) // idioma: no (Expected es de la API)
			}
			t.op, t.next = "add", []byte(next)
		case "delete":
			if !exists {
				return nil, campoerr.Con(diTexto2(textos.RevisionPropuestasParcheBorraAusente, fp.Path, base), campoerr.Dato{Field: "patch", Expected: "un parche contra el tronco actual"}) // idioma: no (Expected es de la API)
			}
			if fp.Hunks != "" { // como git: solo se borra lo que el parche dice que había
				if left, err := udiff.Apply(string(cur), fp.Hunks); err != nil || left != "" {
					return nil, campoerr.Con(diTexto2(textos.RevisionPropuestasParcheBorraDistinto, fp.Path, base), campoerr.Dato{Field: "patch", Expected: "un parche contra el tronco actual"}) // idioma: no (Expected es de la API)
				}
			}
			t.op = "delete"
		default:
			if !exists {
				return nil, campoerr.Con(diTexto2(textos.RevisionPropuestasParcheTocaAusente, src, base), campoerr.Dato{Field: "patch", Expected: "un parche contra el tronco actual"}) // idioma: no (Expected es de la API)
			}
			next := string(cur)
			if fp.Hunks != "" {
				if next, err = udiff.Apply(string(cur), fp.Hunks); err != nil {
					return nil, campoerr.Con(decir(func(c context.Context) string {
						return textos.RevisionPropuestasParcheNoEncaja.T(c, fp.Path, base, Mensaje(c, err))
					}), campoerr.Dato{Field: "patch", Expected: "un parche contra el tronco actual"}) // idioma: no (Expected es de la API)
				}
			}
			t.op, t.next = "modify", []byte(next)
			// El freno sobre las líneas del parche no ve que cambia el cuerpo de una clave: hace falta el archivo de antes.
			if !rule.Blocks(fp.Path) { // a esos los rechaza checkPaths, con su porqué
				edits = append(edits, SecretEdit{Path: fp.Path, Old: cur, New: t.next})
			}
			if fp.Op == "rename" {
				if fp.OldPath != fp.Path && !leaves[fp.Path] {
					_, _, taken, err := s.readHolding(ctx, len(patch)+read.held, p.JigdProject, base, fp.Path)
					if err != nil {
						return nil, err
					}
					if taken {
						return nil, campoerr.Con(diTexto3(textos.RevisionPropuestasParcheMueveOcupado, fp.OldPath, fp.Path, base), campoerr.Dato{Field: "patch", Expected: "un parche contra el tronco actual"}) // idioma: no (Expected es de la API)
					}
				}
				t.op, t.oldPath = "rename", fp.OldPath
			}
		}
		if err := read.add(t); err != nil {
			return nil, err
		}
		out = append(out, t)
		if fp.Op == "rename" { // el origen del renombre se borra
			out = append(out, target{path: fp.OldPath, op: "delete", base: cur, baseExists: exists})
		}
	}
	if err := brakeSecrets(ctx, rule, edits); err != nil {
		return nil, err
	}
	return out, nil
}

// Content es el archivo entero como quedaría (nil si se borra); solo en lo que devuelve Prepare.
func (c Change) Content() []byte { return c.content }

// ---------- crear, actualizar ----------

// Actor es quien actúa sobre una propuesta.
type Actor struct {
	User store.User
}

func personOf(u store.User) Person {
	k := "user"
	if u.Kind == "agent" {
		k = "agent"
	}
	return Person{Kind: k, ID: u.ID, Handle: u.Handle, Display: u.DisplayName}
}

func convActor(u store.User) conv.Actor {
	a := conv.User(u.ID, u.Handle)
	if u.Kind == "agent" {
		a.Kind = "agent"
	}
	return a
}

// checkPolicy aplica la política de entrada (COMUNIDAD §4 y §6): bloqueos, agente con responsable y cupos por responsable.
func (s *Service) checkPolicy(ctx context.Context, p store.Project, u store.User) error {
	if err := s.mayStillPropose(ctx, p, u); err != nil {
		return err
	}
	return s.openFits(ctx, s.q, p, u, s.openCap(ctx, p, u))
}

// mayStillPropose es checkPolicy sin el cupo de abiertas: para lo que no abre nada nuevo.
func (s *Service) mayStillPropose(ctx context.Context, p store.Project, u store.User) error {
	if u.Kind == "agent" && u.ResponsibleUserID == nil && u.ResponsibleOrgID == nil && (s.community == nil || !s.community.AgentsWithoutResponsibleOK(ctx, p.ID)) {
		return diTexto(textos.RevisionPropuestasAgenteSinResponsable)
	}
	if s.community != nil {
		blocked, err := s.community.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			return err
		}
		if blocked {
			return diTexto(textos.RevisionPropuestasNoPuedesProponer)
		}
		// Límites de interacción del proyecto (comunidad/limits.go).
		if err := s.community.Gate(ctx, p, u, community.ActPropose); err != nil {
			if community.IsUser(err) {
				return passOn(err)
			}
			return err
		}
	}
	return nil
}

// openLimit es cuántas propuestas abiertas admite la cuenta en un proyecto; byProject: lo puso quien lo mantiene, no la
// reputación. orgMost es el tope de todos los proyectos de la organización juntos (0: ninguno), que se suma al anterior.
type openLimit struct {
	most      int
	byProject bool
	orgMost   int
}

func (s *Service) openCap(ctx context.Context, p store.Project, u store.User) openLimit {
	out := openLimit{most: MaxOpenFallback}
	if s.community != nil {
		if q, _, err := s.community.QuotasOf(ctx, u); err == nil && q.OpenProposals > 0 {
			out.most = q.OpenProposals
		}
		if n := s.community.OutsiderProposalCap(ctx, p, u); n > 0 && n <= out.most {
			out = openLimit{most: n, byProject: true}
		}
		out.orgMost = s.community.OutsiderOrgProposalCap(ctx, p, u)
	}
	return out
}

// openFits se mira antes de leer nada y otra vez en la transacción que guarda, con el candado de la cuenta: peticiones a la vez
// no se cuelan por encima del cupo.
func (s *Service) openFits(ctx context.Context, q store.Querier, p store.Project, u store.User, limit openLimit) error {
	n, err := openCount(ctx, q, p, u)
	if err != nil {
		return err
	}
	if int(n) >= limit.most {
		if limit.byProject {
			return diTexto2(textos.RevisionPropuestasCupoDeFuera, limit.most, n)
		}
		return diTexto2(textos.RevisionPropuestasCupoDelProyecto, n, limit.most)
	}
	if limit.orgMost <= 0 {
		return nil
	}
	n, err = orgOpenCount(ctx, q, p, u)
	if err != nil {
		return err
	}
	if int(n) >= limit.orgMost {
		return diTexto2(textos.RevisionPropuestasCupoDeLaOrg, limit.orgMost, n)
	}
	return nil
}

// orgOpenCount es cuántas propuestas abiertas cuentan contra quien responde por u en los proyectos de la organización de p.
func orgOpenCount(ctx context.Context, q store.Querier, p store.Project, u store.User) (int64, error) {
	account := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		account = *u.ResponsibleUserID
	} else if u.Kind == "agent" && u.ResponsibleOrgID != nil {
		account = *u.ResponsibleOrgID
	}
	return q.CountOrgOpenProposalsOfResponsible(ctx, store.CountOrgOpenProposalsOfResponsibleParams{OrgID: p.OrgID, Account: account})
}

// openCount es cuántas propuestas abiertas cuentan contra quien responde por u en el proyecto.
func openCount(ctx context.Context, q store.Querier, p store.Project, u store.User) (int64, error) {
	// Los agentes de una organización de fuera comparten el cupo: crear más agentes no da más (COMUNIDAD §1).
	if u.Kind == "agent" && u.ResponsibleUserID == nil && u.ResponsibleOrgID != nil && *u.ResponsibleOrgID != p.OrgID {
		return openCountOfOrgAgents(ctx, q, p, *u.ResponsibleOrgID)
	}
	root := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		root = *u.ResponsibleUserID
	}
	return q.CountOpenProposalsBy(ctx, store.CountOpenProposalsByParams{ProjectID: p.ID, AuthorID: &u.ID, ResponsibleID: &root})
}

// openCountOfOrgAgents suma lo que tienen abierto en el proyecto todos los agentes de una organización.
func openCountOfOrgAgents(ctx context.Context, q store.Querier, p store.Project, org uuid.UUID) (int64, error) {
	agents, err := q.ListAgentsOfOrg(ctx, &org)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, a := range agents {
		id := a.ID
		n, err := q.CountOpenProposalsBy(ctx, store.CountOpenProposalsByParams{ProjectID: p.ID, AuthorID: &id, ResponsibleID: &id})
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// Create guarda una propuesta nueva con su primera versión. Repetir una abierta la devuelve (Proposal.AlreadyOpen; repetida.go).
func (s *Service) Create(ctx context.Context, p store.Project, u store.User, in Input) (Proposal, error) {
	if err := s.TakesNew(ctx, p); err != nil {
		return Proposal{}, err
	}
	if err := s.braked(ctx, p, u.ID, u.Kind); err != nil {
		return Proposal{}, err
	}
	ctx, release, err := reserve(ctx, inputSize(in))
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	if in.who == nil { // antes de rechazar nada: lo rechazado también cuenta
		if err := s.Admit(ctx, p, u, &in); err != nil {
			return Proposal{}, err
		}
	}
	// Antes de crear nada: con una descripción que no se puede leer, la propuesta quedaría sin ella.
	if err := conv.CheckText(ctx, in.Body); err != nil {
		return Proposal{}, err
	}
	who := *in.who
	title := cleanTitle(in.Title)
	if title == "" || len([]rune(title)) > MaxTitle {
		return Proposal{}, campoerr.Con(diTexto1(textos.RevisionPropuestasTituloObligatorio, MaxTitle), campoerr.Dato{Field: "title", Min: 1, Max: MaxTitle})
	}
	// Antes de guardar nada: la descripción se escribe después de crear la propuesta.
	if len(in.Body) > conv.MaxBody {
		return Proposal{}, campoerr.Con(diTexto1(textos.RevisionPropuestasDescripcionLarga, conv.MaxBody>>10), campoerr.Dato{Field: "body", Expected: "bytes", Max: conv.MaxBody})
	}
	if err := s.mayStillPropose(ctx, p, u); err != nil {
		return Proposal{}, err
	}
	// Repetir una abierta no abre nada: habiendo alguna del mismo origen, el cupo de abiertas se mira solo al guardar.
	var twins []store.Proposal
	if !in.released {
		if twins, err = sameOrigin(ctx, s.q, p, u, in, title); err != nil {
			return Proposal{}, err
		}
	}
	if len(twins) == 0 {
		if err := s.openFits(ctx, s.q, p, u, s.openCap(ctx, p, u)); err != nil {
			return Proposal{}, err
		}
	}
	if s.community != nil { // «exige issue aceptada» del interruptor del proyecto (comunidad/policy.go)
		if err := s.community.CheckProposalIssue(ctx, p, u, title+"\n"+in.Body); err != nil {
			if community.IsUser(err) {
				return Proposal{}, passOn(err)
			}
			return Proposal{}, err
		}
	}
	if in.Source != nil {
		if err := s.admitSource(ctx, p, u, *in.Source); err != nil {
			return Proposal{}, err
		}
	}
	var below, belowRev *int32
	if in.On != 0 {
		if in.under, err = s.onto(ctx, p, u, in); err != nil {
			return Proposal{}, err
		}
		n, r := int32(in.On), int32(in.under[len(in.under)-1].Rev)
		below, belowRev = &n, &r
	}
	changes, base, err := s.Prepare(ctx, p, in)
	if err != nil {
		return Proposal{}, err
	}
	if in.Source != nil {
		var authors []string
		err := tope.Heavy.Await(ctx, waitWeight(inputSize(in)+changesLoaded(changes)), func() (err error) {
			authors, err = s.sourceAuthors(ctx, *in.Source)
			return err
		})
		if err != nil {
			return Proposal{}, err
		}
		in.contributors = append(in.contributors, authors...)
	}
	// La primera contribución espera aquí, ya comprobada y con su diff calculado (retenidas.go).
	if err := s.holdProposal(ctx, p, u, in, title, base, changes); err != nil {
		return Proposal{}, err
	}
	open := s.openCap(ctx, p, u)
	pay := payerOf(p, u)
	limited, err := s.limitedRun(ctx, p)
	if err != nil {
		return Proposal{}, err
	}
	var row store.Proposal
	var again *store.Proposal
	err = s.keep(ctx, pay, "", changes, s.capped(ctx, who, true, func(ctx context.Context, q store.Querier) error {
		if err := q.LockProposalLimit(ctx, who.account); err != nil {
			return err
		}
		// Con el candado de la cuenta: de dos aperturas iguales a la vez, la segunda ve la primera.
		if !in.released {
			old, err := s.repeated(ctx, q, p, u, in, title, changes)
			if err != nil {
				return err
			}
			if old != nil {
				again = old
				return errRepeated
			}
		}
		if err := s.openFits(ctx, q, p, u, open); err != nil {
			return err
		}
		n, err := issues.NextNumber(ctx, q, p.ID)
		if errors.Is(err, issues.ErrImporting) {
			return diTexto(textos.RevisionPropuestasTrayendoIssues)
		} else if err != nil {
			return err
		}
		var resp *uuid.UUID
		if u.Kind == "agent" {
			resp = u.ResponsibleUserID
		} else {
			resp = &u.ID
		}
		var srcID *uuid.UUID
		var sf, st *int64
		strunk := ""
		if in.Source != nil {
			strunk = in.Source.Trunk
			id := in.Source.Project.ID
			srcID = &id
			f, t := int64(in.Source.From), int64(in.Source.To)
			sf, st = &f, &t
		}
		pp := personOf(u)
		row, err = q.InsertProposal(ctx, store.InsertProposalParams{
			ProjectID: p.ID, Number: int32(n), Title: title, Trunk: trunks.Principal, BaseTx: int64(base), AuthorKind: pp.Kind, AuthorID: &u.ID,
			AuthorName: u.Handle, AuthorDisplay: u.DisplayName, ResponsibleID: resp, SourceProjectID: srcID, SourceFromTx: sf, SourceToTx: st, SourceTrunk: strunk,
			Draft: in.Draft, BelowNumber: below, BelowRev: belowRev,
		})
		if err != nil {
			return err
		}
		if err := noteContributors(ctx, q, row.ID, u, in.contributors, in.suggesters); err != nil {
			return err
		}
		if err := s.insertRevision(ctx, q, row, 1, base, u.Handle, "Primera versión", changes, pay, !who.member, limited, revSource(p, in.Source)); err != nil { // idioma: no (se guarda con la versión)
			return err
		}
		// Si sale de la cola, su fila se cierra en esta misma transacción: no se abre dos veces.
		return s.conv.MarkReleased(ctx, strconv.Itoa(n))
	}))
	if errors.Is(err, errRepeated) {
		return s.already(ctx, p, u, *again, in, title)
	}
	if err != nil {
		return Proposal{}, err
	}
	s.noteOrigin(ctx, row.ID, u)
	sub := Subject(s.cp(ctx, p), int(row.Number))
	s.follow(ctx, p, int(row.Number), u.ID, conv.ReasonAuthor)
	if strings.TrimSpace(in.Body) != "" {
		// Con los topes de las propuestas ya pasados (topes.go): no cuenta otra vez, ni deja la propuesta sin descripción.
		if err := s.conv.SetDescription(conv.Charged(ctx), sub, convActor(u), in.Body); err != nil {
			return Proposal{}, err
		}
	}
	if in.Draft {
		// Un borrador no avisa a quienes aprueban ni dispara el webhook de «propuesta abierta»: eso llega al marcarla lista.
		_ = s.conv.RecordEvent(ctx, sub, convActor(u), "proposal_drafted", map[string]any{"base_tx": base, "files": len(changes), "created": true})
	} else {
		_ = s.conv.RecordEvent(ctx, sub, convActor(u), "proposal_opened", map[string]any{"base_tx": base, "files": len(changes)})
		s.notifyOpened(ctx, p, row, changes)
		s.askOwners(ctx, p, u, int(row.Number), nil) // pedir_duenos.go
		s.kickTrunk(ctx, p, u, int(row.Number), true)
	}
	s.applyPathLabels(ctx, p, int(row.Number)) // etiquetas_ruta.go
	return s.Get(ctx, p, int(row.Number))
}

// cp arma el proyecto que entiende el módulo de conversación (con el slug de su organización, para los enlaces de los avisos).
func (s *Service) cp(ctx context.Context, p store.Project) conv.Project {
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}
	if o, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
		cp.OrgSlug = o.Slug
	}
	return cp
}

// Project es lo mismo para quien llama desde fuera (la web).
func (s *Service) Project(ctx context.Context, p store.Project) conv.Project { return s.cp(ctx, p) }

// inTx corre f en una transacción con las consultas ligadas a ella.
func (s *Service) inTx(ctx context.Context, f func(ctx context.Context, q store.Querier) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := f(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// revisionSource es de qué proyecto salió una versión (nada: la escribieron aquí).
type revisionSource struct {
	project *uuid.UUID
	outside bool // de otra organización
}

func revSource(p store.Project, in *SourceInput) revisionSource {
	if in == nil {
		return revisionSource{}
	}
	id := in.Project.ID
	return revisionSource{project: &id, outside: in.Project.OrgID != p.OrgID}
}

// limitedRun dice si quien sube no podría entrar este cambio con los límites de su token: entonces tampoco hace que se ejecute
// (mayRun). Se pregunta antes de abrir la transacción que guarda, porque authz pide su propia conexión. Si no se puede
// comprobar, no se guarda nada: la marca no se quita, así que no se pone a ciegas.
func (s *Service) limitedRun(ctx context.Context, p store.Project) (bool, error) {
	who, ok := authz.ActorFrom(ctx)
	if !ok || who.Token == nil || s.access == nil {
		return false, nil
	}
	may, err := s.access.Decide(ctx, who, authz.ProjectLand, authz.ProjectRes(p))
	if err != nil {
		return false, err
	}
	return !may.Allowed, nil
}

// NoteIn es la nota de una versión en el idioma de ctx: las que pone jighub se guardan en español y se traducen al pintar.
func NoteIn(ctx context.Context, note string) string {
	if note == "Primera versión" { // idioma: no (así está guardada)
		return textos.RevisionPropuestasPrimeraVersion.T(ctx)
	}
	if n, ok := strings.CutPrefix(note, "Repartida de "); ok { // idioma: no (así está guardada)
		return textos.RevisionPropuestasRepartidaDe.T(ctx, n)
	}
	if n, ok := strings.CutPrefix(note, "Repartida en "); ok { // idioma: no (así está guardada)
		return textos.RevisionPropuestasRepartidaEn.T(ctx, n)
	}
	return note
}

func (s *Service) insertRevision(ctx context.Context, q store.Querier, row store.Proposal, rev int, base uint64, by, note string, changes []Change, pay payer, outside, limited bool, src revisionSource) error {
	if limited {
		if err := q.LimitProposalRun(ctx, row.ID); err != nil {
			return err
		}
	}
	added, removed := 0, 0
	for _, c := range changes {
		added += c.Added
		removed += c.Removed
	}
	r, err := q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{
		ProposalID: row.ID, Rev: int32(rev), BaseTx: int64(base), Note: note, ByName: by, Files: int32(len(changes)), Added: int32(added), Removed: int32(removed),
		ChargedUser: pay.user, ChargedOrg: pay.org, Outside: outside, SourceProjectID: src.project, SourceOutside: src.outside,
	})
	if err != nil {
		return err
	}
	for i, c := range changes {
		if err := q.InsertProposalChange(ctx, store.InsertProposalChangeParams{
			RevisionID: r.ID, Position: int32(i), Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, BaseHash: c.BaseHash, NewHash: c.NewHash,
			NewContent: c.content, IsBinary: c.Binary, Diff: c.Diff, Added: int32(c.Added), Removed: int32(c.Removed), Reused: c.reused,
		}); err != nil {
			return err
		}
	}
	return nil
}

// AddRevision sube una versión nueva de una propuesta abierta (por ejemplo rehecha contra la punta). La conversación se conserva.
func (s *Service) AddRevision(ctx context.Context, p store.Project, u store.User, number int, in Input) (Proposal, error) {
	if err := s.TakesNew(ctx, p); err != nil {
		return Proposal{}, err
	}
	if err := s.braked(ctx, p, u.ID, u.Kind); err != nil {
		return Proposal{}, err
	}
	ctx, release, err := reserve(ctx, inputSize(in))
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	if err := revisable(cur); err != nil {
		return Proposal{}, err
	}
	in.Title = cleanTitle(in.Title)
	title, body := cur.Title, (*string)(nil)
	if in.Title != "" {
		title = in.Title
	}
	if in.KeepsBody && strings.TrimSpace(in.Body) != "" {
		body = &in.Body
	}
	if err := s.mayRewrite(ctx, p, u, cur, in); err != nil { // moderacion.go
		return Proposal{}, err
	}
	if err := s.mayEdit(ctx, p, u, cur, title, body); err != nil {
		return Proposal{}, err
	}
	who := in.who
	if who == nil {
		if who, err = s.countRevision(ctx, p, u, cur); err != nil {
			return Proposal{}, err
		}
	}
	if len(in.Note) > MaxNote {
		return Proposal{}, campoerr.Con(diTexto1(textos.RevisionPropuestasNotaVersionLarga, MaxNote>>10), campoerr.Dato{Field: "note", Expected: "bytes", Max: MaxNote})
	}
	if len([]rune(strings.TrimSpace(in.Title))) > MaxTitle {
		return Proposal{}, campoerr.Con(diTexto1(textos.RevisionPropuestasTituloLargo, MaxTitle), campoerr.Dato{Field: "title", Min: 1, Max: MaxTitle})
	}
	if in.FromEditor || in.KeepRest {
		if in.Files, err = s.keepUnshown(ctx, p, cur, in.BaseTx, in.Files, in.KeepRest); err != nil {
			return Proposal{}, err
		}
	}
	if in.Source != nil {
		if err := s.admitSource(ctx, p, u, *in.Source); err != nil {
			return Proposal{}, err
		}
	}
	belowRev := cur.BelowRev
	if cur.Below != 0 && !in.unstack {
		if in.Source != nil {
			return Proposal{}, diTexto1(textos.RevisionPropuestasEncimaDeOtra, number)
		}
		low, err := s.Get(ctx, p, cur.Below)
		if err != nil {
			return Proposal{}, err
		}
		switch {
		case low.State != StateMerged:
			on := cur
			if in.onLatest {
				on.BelowRev = low.Rev
			}
			if in.under, err = s.under(ctx, p, on); err != nil {
				return Proposal{}, err
			}
			belowRev = on.BelowRev
		case in.BaseTx != 0 && in.BaseTx < low.MergedTx:
			// Calculada desde antes de que entrara la de abajo, contaría como suyo lo de aquella.
			return Proposal{}, decir(func(c context.Context) string {
				return textos.RevisionPropuestasDeAbajoYaEntro.T(c, low.Number, low.MergedTx) + " " + textos.RevisionPropuestasPonAlDia.T(c, number, low.MergedTx)
			})
		}
	}
	if in.Source != nil {
		if in.keep, err = s.editsToKeep(ctx, cur, *in.Source); err != nil {
			return Proposal{}, err
		}
	}
	changes, base, err := s.Prepare(ctx, p, in)
	if err != nil {
		return Proposal{}, err
	}
	if in.keep != nil {
		in.Note = noteKept(in.Note, in.keep.paths)
	}
	if in.Source != nil {
		var authors []string
		err := tope.Heavy.Await(ctx, waitWeight(inputSize(in)+changesLoaded(changes)), func() (err error) {
			authors, err = s.sourceAuthors(ctx, *in.Source)
			return err
		})
		if err != nil {
			return Proposal{}, err
		}
		in.contributors = append(in.contributors, authors...)
	}
	same := s.sameResult(ctx, cur, cur.Rev, changes) // para las de encima (cadena.go)
	// Cada versión la paga quien la crea; volver a guardar la de la propuesta, quien dice payerOfResave.
	pay := payerOf(p, u)
	if in.keepPayer {
		if pay, err = s.payerOfResave(ctx, p, cur, pay); err != nil {
			return Proposal{}, err
		}
	}
	limited, err := s.limitedRun(ctx, p)
	if err != nil {
		return Proposal{}, err
	}
	// Ni entra una versión a medio unir ni se une una que acaba de cambiar.
	ver := s.versionLock(cur.ID)
	if !ver.LockWithin(2 * time.Second) { // tiene memoria apartada: no se queda esperando una unión larga
		return Proposal{}, pasajero{ver.ocupada(diTexto(textos.RevisionPropuestasUniendoseAhora))}
	}
	if in.keepPayer {
		if err := s.markReused(ctx, cur.ID, pay, changes); err != nil {
			ver.Unlock()
			return Proposal{}, err
		}
	}
	if in.uncut { // hasta aquí solo se leyó; desde que se guarda, lo que sigue a la versión no se pierde al cortar la petición
		var cancel context.CancelFunc
		ctx, cancel = jigd.Uncut(ctx)
		defer cancel()
	}
	// Lo que necesita el registro del cambio de título se pregunta antes de abrir la transacción (authz pide su conexión).
	sub, land := Subject(s.cp(ctx, p), number), in.Title != "" && s.canLand(ctx, p, u)
	var retitled func(context.Context) // avisa del cambio de título, ya confirmado
	err = s.keep(ctx, pay, in.Note, changes, s.capped(ctx, *who, false, func(ctx context.Context, q store.Querier) error {
		row, err := q.GetProposalForUpdate(ctx, store.GetProposalForUpdateParams{ProjectID: p.ID, Number: int32(number)})
		if err != nil {
			return err
		}
		if row.State != StateOpen {
			return diTexto(textos.RevisionPropuestasCambioDeEstado)
		}
		if row.PendingApproval != nil {
			return diTexto1(textos.RevisionPropuestasEsperaZonaSinVersiones, number)
		}
		if int(row.Rev) >= MaxRevisions {
			return tooManyRevisions(number)
		}
		if in.expectRev != 0 && int(row.Rev) != in.expectRev {
			return &ErrVersionChanged{Number: number, Seen: in.expectRev, Current: int(row.Rev), Upload: true}
		}
		if t := strings.TrimSpace(in.Title); t != "" && t != row.Title {
			if seen, ok := ctx.Value(seenTitleKey{}).(string); ok && row.Title != seen {
				return conv.ErrStale
			}
			if len([]rune(t)) > MaxTitle {
				return campoerr.Con(diTexto1(textos.RevisionPropuestasTituloLargo, MaxTitle), campoerr.Dato{Field: "title", Min: 1, Max: MaxTitle})
			}
			if err := q.SetProposalTitle(ctx, store.SetProposalTitleParams{ProjectID: p.ID, Number: int32(number), Title: t}); err != nil {
				return err
			}
			if retitled, err = s.renamed(ctx, q, sub, convActor(u), row.Title, t, !land, int(row.Rev)+1); err != nil {
				return err
			}
		}
		row, err = q.BumpProposalRev(ctx, store.BumpProposalRevParams{ProjectID: p.ID, Number: int32(number), BaseTx: int64(base)})
		if err != nil {
			return err
		}
		if err := noteContributors(ctx, q, row.ID, u, in.contributors, in.suggesters); err != nil {
			return err
		}
		if in.Source != nil { // el origen que se muestra es el de la última versión que lo trajo de otro proyecto
			from, to := int64(in.Source.From), int64(in.Source.To)
			if err := q.SetProposalSource(ctx, store.SetProposalSourceParams{ID: row.ID, SourceProjectID: &in.Source.Project.ID, SourceFromTx: &from, SourceToTx: &to, SourceTrunk: in.Source.Trunk}); err != nil {
				return err
			}
		}
		if in.unstack {
			if err := q.SetProposalBelow(ctx, store.SetProposalBelowParams{ID: row.ID}); err != nil {
				return err
			}
		} else if belowRev != cur.BelowRev {
			n, r := int32(cur.Below), int32(belowRev)
			if err := q.SetProposalBelow(ctx, store.SetProposalBelowParams{ID: row.ID, BelowNumber: &n, BelowRev: &r}); err != nil {
				return err
			}
		}
		if same {
			if err := q.FollowProposalBelow(ctx, store.FollowProposalBelowParams{ProjectID: p.ID, BelowNumber: int32(number), OldRev: row.Rev - 1, NewRev: row.Rev}); err != nil {
				return err
			}
		}
		if !same { // lo de encima se pone al día solo (puesta_al_dia.go)
			if err := s.queueRestack(ctx, q, p, number); err != nil {
				return err
			}
		}
		return s.insertRevision(ctx, q, row, int(row.Rev), base, u.Handle, in.Note, changes, pay, !who.member, limited, revSource(p, in.Source))
	}))
	if err == nil { // quien había dado el visto bueno puede haber puesto algo en esta versión (veredictos.go)
		s.markRelatedVerdicts(ctx, p, number)
	}
	ver.Unlock()
	var stale *ErrVersionChanged
	if errors.As(err, &stale) { // las rutas se leen fuera de la transacción, ya sin la fila bloqueada
		stale.Paths = s.pathsBetween(ctx, cur, stale.Seen, stale.Current)
	}
	if err != nil {
		return Proposal{}, err
	}
	s.noteOrigin(ctx, cur.ID, u)
	if retitled != nil {
		retitled(ctx)
	}
	_ = s.conv.RecordEvent(ctx, sub, convActor(u), "proposal_updated", map[string]any{"base_tx": base, "files": len(changes), "note": in.Note})
	s.closeAsk(ctx, p, int32(number), u.ID) // lo que se le pedía ya está contestado con esta versión
	told := s.askRunAgain(ctx, p, u, cur)   // avisos_falla.go
	s.tellFollowers(ctx, p, number, convActor(u), FollowVersion, told...)
	if !same {
		s.tellAbove(ctx, p, number, &u.ID, "@"+u.Handle, textos.RevisionAvisoCambioDebajo)
	}
	s.autoOff(ctx, p, cur.ID, says(textos.UnionAutoMotivoVersionNueva), &u.ID)
	s.kickTrunk(ctx, p, u, number, true)
	s.askVersionOwners(ctx, p, u, cur) // pedir_duenos.go
	s.applyPathLabels(ctx, p, number)  // etiquetas_ruta.go
	return s.Get(ctx, p, number)
}

func tooManyRevisions(number int) error {
	return diTexto2(textos.RevisionPropuestasDemasiadasVersiones, number, MaxRevisions)
}

// StateText es el estado dentro de una frase, en los dos idiomas.
func StateText(st string) idioma.Texto {
	switch st {
	case StateDraft:
		return textos.RevisionPropuestasEstadoBorrador
	case StateMerged:
		return textos.RevisionPropuestasEstadoUnida
	case StateClosed:
		return textos.RevisionPropuestasEstadoCerrada
	}
	return textos.RevisionPropuestasEstadoAbierta
}

// Rebase sube una versión nueva con el mismo contenido de la propuesta ya puesto al día sobre la punta, si entra limpio. Si no,
// devuelve ErrNeedsUpdate con las rutas que chocan: quien propone las rehace a mano. version es la que se miraba.
func (s *Service) Rebase(ctx context.Context, p store.Project, u store.User, number, version int) (Proposal, error) {
	return s.rebase(ctx, p, u, number, version, rebaseOpts{})
}

// rebaseOpts: note es la nota de la versión (si no, la de siempre); unstack la saca de la cadena (cadena.go).
type rebaseOpts struct {
	note    string
	unstack bool
}

func (s *Service) rebase(ctx context.Context, p store.Project, u store.User, number, version int, opts rebaseOpts) (Proposal, error) {
	if err := s.TakesNew(ctx, p); err != nil { // antes de «ya está al día» y de leer de jig
		return Proposal{}, err
	}
	ctx, release, err := s.reserveChangeOf(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	if cur.Rev != version {
		return Proposal{}, s.versionChanged(ctx, cur, version)
	}
	who, err := s.countRevision(ctx, p, u, cur) // antes de leer de jig
	if err != nil {
		return Proposal{}, err
	}
	on, moved := cur, false // encadenada: se rehace sobre lo último de la de abajo (cadena.go)
	switch {
	case opts.unstack:
		if cur.Below == 0 {
			return Proposal{}, diTexto1(textos.RevisionPropuestasNoEstaEncadenada, number)
		}
		low, err := s.Get(ctx, p, cur.Below)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Proposal{}, err
		}
		if err == nil && low.State != StateClosed {
			reverted, err := s.revertedBelow(ctx, cur, s.jigReverts())
			if err != nil {
				return Proposal{}, err
			}
			if reverted == 0 {
				return Proposal{}, diTexto2(textos.RevisionPropuestasNoSaleDeLaCadena, number, cur.Below)
			}
		}
		on.Below, on.BelowRev, moved = 0, 0, true
	case cur.Below != 0:
		low, err := s.Get(ctx, p, cur.Below)
		if err != nil {
			return Proposal{}, err
		}
		if low.State != StateMerged {
			on.BelowRev, moved = low.Rev, low.Rev != cur.BelowRev
		}
	}
	plan, tip, err := s.plan(ctx, p, on)
	if err != nil {
		return Proposal{}, err
	}
	if bad := plan.clashes(); len(bad) > 0 {
		return Proposal{}, &ErrNeedsUpdate{Tip: tip, Clashes: bad}
	}
	var files []FileInput
	for _, a := range plan.items {
		switch a.action {
		case actWrite:
			files = append(files, FileInput{Path: a.change.Path, Content: a.content, Executable: a.change.Executable, SetMode: a.change.ModeOnly()})
		case actDelete:
			files = append(files, FileInput{Path: a.change.Path, Delete: true})
		}
		if a.change.Op == "rename" && a.change.OldPath != "" {
			files = append(files, FileInput{Path: a.change.OldPath, Delete: true})
		}
	}
	if len(files) == 0 {
		return Proposal{}, diTexto1(textos.RevisionPropuestasNadaQueActualizar, tip)
	}
	if tip == cur.BaseTx && !moved {
		return Proposal{}, diTexto1(textos.RevisionPropuestasYaAlDia, tip)
	}
	return s.AddRevision(ctx, p, u, number, Input{BaseTx: tip, Files: files, expectRev: version, who: who, keepPayer: true, onLatest: true, unstack: opts.unstack,
		Note: cmp.Or(opts.note, fmt.Sprintf("Puesta al día sobre @%d", tip))}) // idioma: no (se guarda con la versión)
}

// ---------- leer ----------

func fromRow(r store.Proposal) Proposal {
	pr := Proposal{
		ID: r.ID, Number: int(r.Number), Title: r.Title, State: r.State, Trunk: r.Trunk, Rev: int(r.Rev), BaseTx: uint64(r.BaseTx),
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
		Author: Person{Kind: r.AuthorKind, Handle: r.AuthorName, Display: r.AuthorDisplay},
	}
	if r.AuthorID != nil {
		pr.Author.ID = *r.AuthorID
	}
	if r.SourceProjectID != nil && r.SourceFromTx != nil && r.SourceToTx != nil {
		pr.Source = &Source{ProjectID: *r.SourceProjectID, Trunk: r.SourceTrunk, From: uint64(*r.SourceFromTx), To: uint64(*r.SourceToTx)}
	}
	pr.SourceGone = r.SourceProjectID == nil && r.SourceFromTx != nil // la base pone a nulo el origen al borrarse (ON DELETE SET NULL)
	pr.SplitPart = r.SplitGroup != nil
	if r.MergedTx != nil {
		pr.MergedTx = uint64(*r.MergedTx)
	}
	pr.MergedAt = r.MergedAt.Time
	if r.MergedByName != nil {
		pr.MergedBy = *r.MergedByName
	}
	if r.Authorship != nil {
		pr.Authorship = *r.Authorship
	}
	if r.ClosedBy != nil {
		pr.ClosedBy = *r.ClosedBy
	}
	if r.CloseReason != nil {
		pr.CloseReason = *r.CloseReason
	}
	pr.ClosedAt = r.ClosedAt.Time
	if r.ChecksApprovedBy != nil {
		pr.ChecksOK = *r.ChecksApprovedBy
	}
	pr.Draft = r.Draft
	pr.project = r.ProjectID
	if r.MilestoneID != nil {
		pr.MilestoneID = *r.MilestoneID
	}
	pr.restackFor, pr.restackWhy = derefStr(r.RestackFor), derefStr(r.RestackWhy)
	pr.restackTries, pr.restackAgain = int(r.RestackTries), r.RestackAgainAt.Time
	if r.BelowNumber != nil && r.BelowRev != nil {
		pr.Below, pr.BelowRev = int(*r.BelowNumber), int(*r.BelowRev)
	}
	if r.PendingApproval != nil {
		pr.PendingApproval = *r.PendingApproval
	}
	if r.PendingByName != nil {
		pr.PendingBy = *r.PendingByName
	}
	pr.PendingAt = r.PendingAt.Time
	pr.ZoneBySuggester = r.ZoneBySuggester
	pr.MergedBySuggester = r.MergedBySuggester
	return pr
}

// ErrNotFound dice que la propuesta no existe en el proyecto.
var ErrNotFound = idioma.NuevoError(textos.RevisionPropuestasNoEncontrada)

// Get lee una propuesta con las cifras de su versión actual.
func (s *Service) Get(ctx context.Context, p store.Project, n int) (Proposal, error) {
	r, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrNotFound
	}
	if err != nil {
		return Proposal{}, err
	}
	pr := fromRow(r)
	rev, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: r.ID, Rev: r.Rev})
	if err != nil {
		return Proposal{}, err
	}
	pr.Files, pr.Added, pr.Removed = int(rev.Files), int(rev.Added), int(rev.Removed)
	return pr, nil
}

// Many es Get de varias a la vez, por número; las que no existen no salen.
func (s *Service) Many(ctx context.Context, p store.Project, numbers []int) (map[int]Proposal, error) {
	ns := make([]int32, len(numbers))
	for i, n := range numbers {
		ns[i] = int32(n)
	}
	rows, err := s.q.ListProposalsByNumber(ctx, store.ListProposalsByNumberParams{ProjectID: p.ID, Numbers: ns})
	if err != nil {
		return nil, err
	}
	out := make(map[int]Proposal, len(rows))
	for _, r := range rows {
		pr := fromRow(r.Proposal)
		pr.Files, pr.Added, pr.Removed = int(r.Files), int(r.Added), int(r.Removed)
		out[pr.Number] = pr
	}
	return out, nil
}

// Revisions lista las versiones subidas.
func (s *Service) Revisions(ctx context.Context, pr Proposal) ([]Revision, error) {
	rs, err := s.q.ListProposalRevisions(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Revision, 0, len(rs))
	for _, r := range rs {
		v := Revision{Rev: int(r.Rev), BaseTx: uint64(r.BaseTx), By: r.ByName, Note: r.Note, Files: int(r.Files), Added: int(r.Added), Removed: int(r.Removed), At: r.CreatedAt.Time}
		if r.SourceProjectID != nil {
			v.Source = *r.SourceProjectID
		}
		out = append(out, v)
	}
	return out, nil
}

// Changes son los archivos de una versión (la actual si rev es 0), sin el contenido entero. De lo que se borró viene la fila sin
// diff (Purged): se rearma de uno en uno, con File.
func (s *Service) Changes(ctx context.Context, pr Proposal, rev int) ([]Change, error) {
	if rev == 0 {
		rev = pr.Rev
	}
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListProposalChanges(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, c := range rows {
		out = append(out, Change{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, Binary: c.IsBinary, Added: int(c.Added), Removed: int(c.Removed), Diff: c.Diff, Size: c.Size, BaseHash: c.BaseHash, NewHash: c.NewHash, Purged: c.PurgedBytes != nil})
	}
	return out, nil
}

// Files son los archivos de una versión (la actual si rev es 0) sin contenidos ni diffs: no carga nada pesado.
func (s *Service) Files(ctx context.Context, pr Proposal, rev int) ([]Change, error) {
	if rev == 0 {
		rev = pr.Rev
	}
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListProposalFiles(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, c := range rows {
		out = append(out, Change{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, Binary: c.IsBinary, Added: int(c.Added), Removed: int(c.Removed), DiffOmitted: c.HasDiff, BaseHash: c.BaseHash, NewHash: c.NewHash, Purged: c.Purged})
	}
	return out, nil
}

// OldSide dice contra qué están numeradas las líneas viejas del diff de path (la ruta de antes) en la versión actual: la base de
// la versión y la huella que tenía el archivo allí. ok=false si la versión no lo toca, el archivo no existía o su diff ya no está
// guardado: lo que se rearma puede salir de otro cambio (purgadas.go).
func (s *Service) OldSide(ctx context.Context, pr Proposal, path string) (base uint64, hash string, ok bool, err error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return 0, "", false, err
	}
	rows, err := s.q.ListProposalFiles(ctx, r.ID)
	if err != nil {
		return 0, "", false, err
	}
	for _, c := range rows {
		was := c.Path
		if c.OldPath != "" {
			was = c.OldPath
		}
		if was == path && c.BaseHash != "" && !c.Purged {
			return uint64(r.BaseTx), c.BaseHash, true, nil
		}
	}
	return 0, "", false, nil
}

// FileDiff es el diff de un archivo de la versión actual; found=false si la versión no lo toca. Es para quien tiene sesión (ancla
// comentarios): rearma lo borrado y, si no puede, lo dice en vez de dar un diff vacío.
func (s *Service) FileDiff(ctx context.Context, p store.Project, pr Proposal, path string) (diff string, found bool, err error) {
	c, found, err := s.File(ctx, p, pr, path, true)
	if err == nil && c.Missing != "" {
		err = &Error{Msg: c.Missing, Dicho: c.MissingIn}
	}
	return c.Diff, found, err
}

// File es un archivo de la versión actual con su diff. Si se borró la copia, se rearma desde el tronco solo con signedIn: leer
// de jig no lo puede provocar una visita anónima.
func (s *Service) File(ctx context.Context, p store.Project, pr Proposal, path string, signedIn bool) (Change, bool, error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return Change{}, false, err
	}
	c, err := s.q.GetProposalFile(ctx, store.GetProposalFileParams{RevisionID: r.ID, Path: path})
	if errors.Is(err, pgx.ErrNoRows) {
		return Change{}, false, nil
	}
	if err != nil {
		return Change{}, false, err
	}
	ch := Change{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, Binary: c.IsBinary, Added: int(c.Added), Removed: int(c.Removed), Diff: c.Diff, BaseHash: c.BaseHash, NewHash: c.NewHash, Purged: c.PurgedBytes != nil}
	switch {
	case !ch.Rebuildable():
	case !signedIn:
		merged := pr.MergedTx
		ch.lacks(func(ctx context.Context) string { return PurgedNoteIn(ctx, merged) })
	default:
		held, release, err := tope.Heavy.Reserve(ctx, viewWeight(*c.PurgedBytes)) // el turno de las operaciones caras
		if err != nil {
			return Change{}, false, err
		}
		defer release()
		s.rebuild(held, p, pr.MergedTx, uint64(r.BaseTx), &ch)
	}
	return ch, true, nil
}

func (s *Service) changesFull(ctx context.Context, pr Proposal) ([]Change, error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, c := range rows {
		if c.PurgedBytes != nil { // un archivo sin copia no es un archivo vacío: nadie actúa con él
			return nil, purgedContent(c.Path)
		}
		out = append(out, Change{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, Binary: c.IsBinary, Added: int(c.Added), Removed: int(c.Removed), Diff: c.Diff, Size: int64(len(c.NewContent)), BaseHash: c.BaseHash, NewHash: c.NewHash, content: c.NewContent})
	}
	return out, nil
}

// FileContent es un archivo de la versión actual con su contenido entero (para precargar el editor de una versión nueva).
type FileContent struct {
	Path    string
	Content []byte
	Delete  bool
	Hidden  bool // no sale en el formulario de una versión nueva (editor.go)
	// Lo que hay que contar de uno que choca o cambió de sitio (choque_a_mano.go).
	Marked    bool   // lleva las dos versiones entre marcas
	MovedFrom string // principal lo renombró: Path es el nombre de ahora
	Gone      bool   // principal ya no lo tiene
}

// ContentsOnTip son los archivos de la versión actual puestos sobre la punta de ahora, para partir de ellos al subir la
// siguiente: lo que principal cambió y no choca se conserva. stale son los que hay que mirar: los que chocan, con las dos
// versiones entre marcas si se pudo (si no, el contenido de la propuesta, sin lo que entró después), y los que principal
// renombró, con su nombre de ahora.
func (s *Service) ContentsOnTip(ctx context.Context, p store.Project, pr Proposal) (files []FileContent, stale []string, err error) {
	ctx, release, err := s.ReserveView(ctx, pr)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	m, _, err := s.plan(ctx, p, pr)
	if err != nil {
		return nil, nil, err
	}
	changes := make([]Change, len(m.items))
	for i, it := range m.items {
		changes[i] = it.change
	}
	shown := inEditor(changes)
	for i, it := range m.items {
		f := FileContent{Path: it.change.Path, Content: it.change.content, Delete: it.change.Op == "delete", Hidden: !shown[i]}
		switch it.action {
		case actWrite:
			f.Content = it.content
		case actClash:
			clean := shown[i] && s.byHand(ctx, p, pr, m.tip, it, changesLoaded(changes), &f)
			if !clean || f.MovedFrom != "" {
				stale = append(stale, f.Path)
			}
		}
		files = append(files, f)
	}
	return files, stale, nil
}

// ListFilter filtra la lista plana que usa la API; la web usa Query y Search.
type ListFilter struct {
	State  string // open | merged | closed | draft | "" (todas)
	Author string
	Limit  int
	Page   int    // de Limit en Limit, desde 1; 0 = la primera
	Q      string // además, una búsqueda con la sintaxis de ParseQuery
	Me     string // quién es «yo» en Q
}

// List devuelve una página de las propuestas de un proyecto, las más nuevas primero (Limit, hasta 100).
func (s *Service) List(ctx context.Context, p store.Project, f ListFilter) ([]Proposal, error) {
	res, err := s.Search(ctx, p, f.query())
	return res.Items, err
}

// ErrCursor es un cursor de ListAfter que no apunta a nada de este proyecto.
var ErrCursor = idioma.NuevoError(textos.RevisionPropuestasCursorNoVale)

// CursorOf apunta a pr dentro de la lista de f: su número y, si el orden no es el de creación, el valor que la ordenaba.
func CursorOf(f ListFilter, pr Proposal) string {
	n := strconv.Itoa(pr.Number)
	switch f.query().Sort {
	case "actividad":
		return n + "@" + strconv.FormatInt(pr.ActivityAt.UnixMicro(), 10)
	case "comentadas":
		return n + "@" + strconv.Itoa(pr.Comments)
	}
	return n
}

// ListAfter son hasta n propuestas de las que van después de cursor (vacío: desde el principio), sin las cifras de cada
// estado. Lo que entre o deje de cumplir el filtro entre dos llamadas no mueve el resto.
func (s *Service) ListAfter(ctx context.Context, p store.Project, f ListFilter, cursor string, n int) ([]Proposal, error) {
	q := f.query()
	params, empty, err := s.params(ctx, p, q)
	if err != nil || empty {
		return nil, err
	}
	params.MaxRows = int32(n)
	if cursor != "" {
		num, key, keyed := strings.Cut(cursor, "@")
		after, err := strconv.ParseInt(num, 10, 32)
		if err != nil || after < 1 || keyed != (q.Sort == "actividad" || q.Sort == "comentadas") {
			return nil, ErrCursor
		}
		if keyed {
			if params.AfterKey, err = strconv.ParseInt(key, 10, 64); err != nil {
				return nil, ErrCursor
			}
		}
		params.AfterNumber = int32(after)
		if _, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: params.AfterNumber}); errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCursor
		} else if err != nil {
			return nil, err
		}
	}
	return s.rows(ctx, params)
}

func (f ListFilter) query() Query {
	q := ParseQuery(f.Q)
	switch f.State {
	case StateDraft:
		q.State, q.Draft = StateOpen, "borrador"
	case "":
	default:
		q.State = f.State
	}
	if f.Author != "" {
		q.Author = f.Author
	}
	q.Limit, q.Page, q.Me = f.Limit, f.Page, f.Me
	return q
}

// Counts cuenta las propuestas por estado.
func (s *Service) Counts(ctx context.Context, p store.Project) (open, merged, closed int, err error) {
	rows, err := s.q.CountProposals(ctx, p.ID)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, r := range rows {
		switch r.State {
		case StateOpen:
			open = int(r.N)
		case StateMerged:
			merged = int(r.N)
		case StateClosed:
			closed = int(r.N)
		}
	}
	return open, merged, closed, nil
}

// MergedAt dice qué propuestas entraron como cada @N (para marcar el origen de un land en su página).
func (s *Service) MergedAt(ctx context.Context, p store.Project, txs []uint64) (map[uint64]Proposal, error) {
	ids := make([]int64, len(txs))
	for i, t := range txs {
		ids[i] = int64(t)
	}
	rows, err := s.q.ListProposalsMergedInto(ctx, store.ListProposalsMergedIntoParams{ProjectID: p.ID, Column2: ids})
	if err != nil {
		return nil, err
	}
	out := map[uint64]Proposal{}
	for _, r := range rows {
		if r.MergedTx == nil {
			continue
		}
		out[uint64(*r.MergedTx)] = Proposal{Number: int(r.Number), Title: r.Title, Author: Person{Handle: r.AuthorName}, MergedTx: uint64(*r.MergedTx)}
	}
	return out, nil
}

// ---------- cerrar (reabrir: reabrir.go) ----------

// Close cierra una propuesta abierta. reason: manual (quien puede unir) o author (quien la propuso): CloseReasonFor; spam
// entra por CloseAsSpam.
func (s *Service) Close(ctx context.Context, p store.Project, u store.User, number int, reason, note string) error {
	if len(note) > MaxNote {
		return campoerr.Con(diTexto1(textos.RevisionPropuestasNotaCierreLarga, MaxNote>>10), campoerr.Dato{Field: "note", Expected: "bytes", Max: MaxNote})
	}
	r, err := s.closeRow(ctx, p, number, u, reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return diTexto1(textos.RevisionPropuestasNoEstaAbierta, number)
	}
	if err != nil {
		return err
	}
	sub := Subject(s.cp(ctx, p), number)
	_ = s.conv.RecordEvent(ctx, sub, convActor(u), "proposal_closed", map[string]any{"reason": reason, "note": note})
	s.autoOff(ctx, p, r.ID, says(textos.UnionAutoMotivoSeCerro), &u.ID)
	s.closeTrunkOf(ctx, p, r.ID, "", "propuesta cerrada: "+reason) // idioma: no (se guarda en jig)
	var told []uuid.UUID
	if to, ok := recipientOf(r); ok && (reason == ReasonManual || reason == ReasonSpam) && to != u.ID {
		what := textos.RevisionAvisoCerro
		if reason == ReasonSpam {
			what = textos.RevisionAvisoCerroSpam
		}
		told = s.notifyAuthorIn(ctx, p, r, &u.ID, "@"+u.Handle, what.T, "closed")
	}
	s.tellFollowers(ctx, p, number, convActor(u), FollowClosed, told...)
	s.tellAbove(ctx, p, number, &u.ID, "@"+u.Handle, textos.RevisionAvisoCerroDebajo)
	s.tellDependents(ctx, p, number, &u.ID, "@"+u.Handle, textos.RevisionAvisoCerroDependencia)
	return nil
}

// closeRow marca la propuesta cerrada con el cerrojo con el que se une: cerrarla mientras jig la está entrando la dejaría
// «cerrada» con el código en el tronco, y lo cerrado se puede borrar (liberar.go).
func (s *Service) closeRow(ctx context.Context, p store.Project, number int, u store.User, reason string) (store.Proposal, error) {
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return store.Proposal{}, err
	}
	ver := s.versionLock(cur.ID)
	ver.Lock()
	defer ver.Unlock()
	// La autora solo necesita seguir activa (puede retirar lo suyo aunque ya no proponga aquí); cerrar lo de otra pide el permiso.
	act, res := authz.UserRead, authz.UserRes(u.ID)
	if reason != ReasonAuthor {
		act, res = authz.ProjectLand, authz.ProjectRes(p)
	}
	if err := s.still(ctx, u.ID, act, res); err != nil {
		return store.Proposal{}, err
	}
	if cur, err = s.Get(ctx, p, number); err != nil {
		return store.Proposal{}, err
	}
	if cur.PendingApproval != "" {
		return store.Proposal{}, diTexto1(textos.RevisionPropuestasEsperaZonaSinCerrar, number)
	}
	return s.q.CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: int32(number), ClosedBy: &u.Handle, CloseReason: &reason})
}

// ApproveChecks anota que un miembro aprobó correr las pruebas de la versión rev, la que miró: hasta entonces el código de quien
// no puede entrar cambios no se sube al tronco corto de la propuesta ni se prueba (troncos.go, `mayRun`). Si entretanto entró
// otra versión, no aprueba nada.
func (s *Service) ApproveChecks(ctx context.Context, p store.Project, u store.User, number, rev int) error {
	owners, err := s.RunnerOwners(ctx, p)
	if err != nil {
		return err
	}
	if RunnerVeto(owners, u.Handle) != "" {
		return decir(func(c context.Context) string { return RunnerVetoIn(c, owners, u.Handle) })
	}
	n, err := s.q.ApproveProposalChecks(ctx, store.ApproveProposalChecksParams{ProjectID: p.ID, Number: int32(number), ChecksApprovedBy: &u.Handle, Rev: int32(rev)})
	if err != nil {
		return err
	}
	if n == 0 {
		pr, err := s.Get(ctx, p, number)
		if err != nil {
			return err
		}
		return s.versionChanged(ctx, pr, rev)
	}
	if err := s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), "proposal_checks_approved", nil); err != nil {
		return err
	}
	s.kickTrunk(ctx, p, u, number, true)
	return nil
}

// announced dice si la línea de tiempo ya tiene la propuesta como abierta o lista. Si no se puede leer, se da por no
// anunciada: es peor perder el aviso que repetirlo.
func (s *Service) announced(ctx context.Context, sub conv.Subject) bool {
	evs, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return false
	}
	for _, e := range evs {
		if e.Kind == "proposal_opened" || e.Kind == "proposal_ready" {
			return true
		}
	}
	return false
}

// draftByPerson dice si el borrador de la #number lo puso una persona, o no consta quién, y quién fue (vacío si no consta): es lo
// último que la dejó en borrador. Lo que una persona frenó así no lo suelta un agente (MarkReady); al repartir, las partes lo
// conservan (`by_person`, `held_by`).
func (s *Service) draftByPerson(ctx context.Context, p store.Project, number int) (string, bool, error) {
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: fmt.Sprint(number)})
	if err != nil {
		return "", false, err
	}
	for i := len(events) - 1; i >= 0; i-- {
		switch events[i].Kind {
		case "proposal_drafted":
			var d struct {
				ByPerson bool   `json:"by_person"`
				HeldBy   string `json:"held_by"`
			}
			if err := json.Unmarshal(events[i].Data, &d); err != nil {
				return "", false, err
			}
			if d.ByPerson {
				return d.HeldBy, true, nil
			}
			if events[i].ActorKind != "agent" {
				return events[i].ActorName, true, nil
			}
			return "", false, nil
		case "proposal_ready":
			return "", true, nil
		}
	}
	return "", true, nil
}

// MarkReady saca una propuesta del borrador: queda lista para revisión y avisa a quienes aprueban. Un agente solo saca de
// borrador lo que dejó así un agente: la regla vale para todas las rutas.
func (s *Service) MarkReady(ctx context.Context, p store.Project, u store.User, number int) error {
	if agentID(ctx, u) != uuid.Nil {
		cur, err := s.Get(ctx, p, number)
		if err != nil {
			return err
		}
		if cur.Draft {
			who, held, err := s.draftByPerson(ctx, p, number)
			if err != nil {
				return err // ante la duda, sigue en borrador
			}
			if held && who == "" {
				no := diTexto1(textos.RevisionPropuestasBorradorSinAutor, number)
				no.Forbidden = true
				return no
			}
			if held {
				no := diTexto2(textos.RevisionPropuestasBorradorDeOtro, number, who)
				no.Forbidden = true
				return no
			}
		}
	}
	row, err := s.q.SetProposalDraft(ctx, store.SetProposalDraftParams{ProjectID: p.ID, Number: int32(number), Draft: false})
	if errors.Is(err, pgx.ErrNoRows) {
		return diTexto1(textos.RevisionPropuestasNoEsBorrador, number)
	}
	if err != nil {
		return err
	}
	// Una que nació borrador se anuncia como abierta la primera vez que queda lista, y solo esa (webhooks y feed).
	sub := Subject(s.cp(ctx, p), number)
	announced := s.announced(ctx, sub)
	_ = s.conv.RecordEvent(ctx, sub, convActor(u), "proposal_ready", nil)
	if !announced {
		s.conv.Announce(ctx, sub, convActor(u), "proposal_opened")
	}
	if pr, err := s.Get(ctx, p, number); err == nil {
		changes, _ := s.Files(ctx, pr, 0)
		s.notifyOpened(ctx, p, row, changes)
	}
	s.askOwners(ctx, p, u, number, nil) // pedir_duenos.go
	s.kickTrunk(ctx, p, u, number, true)
	return nil
}

// MarkDraft devuelve una propuesta abierta a borrador: deja de poder unirse hasta que se marque lista otra vez.
func (s *Service) MarkDraft(ctx context.Context, p store.Project, u store.User, number int) error {
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	// Con el cerrojo de versión: con «Unir» en marcha, volver a borrador diría que sí y la propuesta entraría igual.
	ver := s.versionLock(cur.ID)
	if !ver.LockWithin(2 * time.Second) {
		return ver.ocupada(diTexto(textos.RevisionPropuestasSubiendoOUniendo))
	}
	defer ver.Unlock()
	if _, err := s.q.SetProposalDraft(ctx, store.SetProposalDraftParams{ProjectID: p.ID, Number: int32(number), Draft: true}); errors.Is(err, pgx.ErrNoRows) {
		return diTexto1(textos.RevisionPropuestasNoPasaABorrador, number)
	} else if err != nil {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), "proposal_drafted", nil)
	s.autoOff(ctx, p, cur.ID, says(textos.UnionAutoMotivoBorrador), &u.ID)
	return nil
}
