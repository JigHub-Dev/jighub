// Package migrate trae a un proyecto de jighub lo que un repositorio de otro sistema (hoy GitHub) tiene además del código:
// etiquetas, hitos, issues, versiones y pull requests, con un asistente de una sola pantalla que lo orquesta como un trabajo
// reanudable de la cola (docs/MIGRACION.md).
//
// Este archivo es la interfaz que cada origen implementa. Un origen nuevo (GitLab…) solo escribe un Provider y lo registra con
// Register: el motor (service.go, pieces.go) y la pantalla no cambian.
package migrate

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issueimport"
	"jighub/internal/textos"
)

// Piezas que se pueden migrar, en el orden en que corren. El código no se trae: se sube antes con `jig git upload`, y lo demás se
// enlaza con los @N de esa historia.
const (
	PieceLabels     = "labels"
	PieceMilestones = "milestones"
	PieceIssues     = "issues"
	PieceReleases   = "releases"
	PiecePulls      = "pulls"
	// PieceWiki es de GitLab, Gitea y Forgejo (wiki.go).
	PieceWiki = "wiki"
	// PieceDiscussions es solo de GitHub (discussions.go).
	PieceDiscussions = "discussions"
)

// Pieces es el orden fijo de las piezas.
var Pieces = []string{PieceLabels, PieceMilestones, PieceIssues, PieceReleases, PiecePulls, PieceWiki, PieceDiscussions}

// PieceTitle es el nombre de una pieza para la persona.
func PieceTitle(piece string) string { return PieceTitleIn(textos.EntregaAES(), piece) }

// PieceTitleIn es PieceTitle en el idioma de ctx.
func PieceTitleIn(ctx context.Context, piece string) string {
	switch piece {
	case PieceLabels:
		return textos.EntregaFPiezaEtiquetas.T(ctx)
	case PieceMilestones:
		return textos.EntregaFPiezaHitos.T(ctx)
	case PieceIssues:
		return textos.EntregaFPiezaIssues.T(ctx)
	case PieceReleases:
		return textos.EntregaFPiezaVersiones.T(ctx)
	case PiecePulls:
		return textos.EntregaFPiezaPullsTodos.T(ctx)
	case PieceWiki:
		return "Wiki"
	case PieceDiscussions:
		return textos.EntregaFPiezaDiscusiones.T(ctx)
	case PieceCode:
		return textos.ComunCodigo.T(ctx)
	}
	return piece
}

// ValidPiece dice si es una pieza conocida.
func ValidPiece(piece string) bool {
	for _, p := range Pieces {
		if p == piece {
			return true
		}
	}
	return false
}

// PieceOffered dice si ese origen tiene la pieza. Bitbucket Cloud no tiene etiquetas, hitos ni versiones, y retiró sus issues
// y sus wikis el 20 de agosto de 2026: de ahí solo se traen los pull requests. Las discusiones son solo de GitHub.
func PieceOffered(provider, piece string) bool {
	if piece == PieceDiscussions {
		return provider == "github"
	}
	if piece == PieceWiki { // las otras wikis solo se pueden clonar con git
		return provider == "gitlab" || provider == "gitea"
	}
	return provider != "bitbucket" || piece == PiecePulls
}

// Label es una etiqueta de origen.
type Label struct {
	Name        string
	Color       string // seis cifras hexadecimales, con o sin «#»
	Description string
}

// Milestone es un hito de origen.
type Milestone struct {
	Title       string
	Description string
	Due         *time.Time
	Closed      bool
	CreatedAt   time.Time  // cero si el origen no la da
	ClosedAt    *time.Time // ídem
}

// Release es una versión de origen con el commit al que apunta su tag.
type Release struct {
	Tag         string
	Title       string
	Body        string // markdown tal cual está en el origen
	Author      string // quien la publicó
	URL         string
	CommitSHA   string // commit al que apunta el tag, ya sin capas de tag anotado; vacío si el origen no lo dijo
	Draft       bool
	Prerelease  bool
	CreatedAt   time.Time
	PublishedAt time.Time
	// Files son los archivos adjuntos, si el origen los sabe traer (FileFetcher). FilesOver son los que pasaban de lo que una
	// versión admite y ni se listan.
	Files     []ReleaseFile
	FilesOver int
}

// ReleaseFile es un archivo adjunto de una versión de origen.
type ReleaseFile struct {
	ID       string // con qué pedirlo
	Name     string
	Size     int64  // el que declara el origen
	NoSize   bool   // el origen no dice cuánto mide (GitLab)
	External bool   // es un enlace a otro sitio: no hay archivo que traer
	Why      string // por qué el origen ya sabe que no se puede traer; vacío si se puede
	Digest   string // la suma que declara el origen («sha256:…»), si la da
	Web      string // dirección de descarga fuera de la API (GitHub): sin token no gasta el cupo
}

// FileFetcher lo cumple un Provider que sabe descargar los adjuntos de las versiones. FetchFile entrega el contenido a save,
// cuyo error devuelve tal cual; un fallo que solo afecta a ese archivo cuenta como issueimport.ErrAttachment.
type FileFetcher interface {
	FetchFile(ctx context.Context, f ReleaseFile, save func(io.Reader) error) error
}

// PullRequest es un pull request (o merge request) cerrado de origen. La conversación se pide aparte con Conversation, para no
// gastar peticiones en los que no cambiaron.
type PullRequest struct {
	Number int
	// Ref es cómo lo llama el origen en un texto («!12» en GitLab); vacío es «#» y el número.
	Ref    string
	Title  string
	Body   string
	Author string
	// AuthorKey es con lo que se compara a quien migra cuando el nombre no identifica (Bitbucket); "*": no se sabe quién es.
	AuthorKey string
	URL       string
	Merged    bool
	MergeSHA  string // commit de fusión, de la fusión «squash» o del último de una fusión «rebase»; vacío si no se unió
	HeadRef   string
	BaseRef   string
	// De los abiertos: el commit de la rama a la que apunta (en Gitea, el común con la suya), el de la suya y si es un borrador.
	BaseSHA, HeadSHA string
	Draft            bool
	Labels           []Label
	Milestone        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	ClosedAt         time.Time
	MergedAt         time.Time
}

// Display es la referencia del pull request como se ve en un texto: «#12» en GitHub, «!12» en GitLab.
func (p PullRequest) Display() string {
	if p.Ref != "" {
		return p.Ref
	}
	return "#" + itoa(p.Number)
}

// Comment es una intervención en la conversación de un pull request.
type Comment struct {
	Kind      string // issue | review | line
	ID        int64  // único dentro de su Kind
	Author    string
	Body      string
	URL       string
	Path      string // solo en line: el archivo comentado
	Line      int
	Verdict   string // solo en review: approved | changes_requested | commented
	CreatedAt time.Time
	// Solo en line, para anclarlo al diff del cambio: el trozo de diff que comentaba (formato unificado, acaba en la línea
	// comentada), su lado («LEFT» es el de antes), los números de línea de ese trozo y a qué comentario contesta.
	Side      string
	Hunk      string
	HunkLine  int
	HunkStart int
	ReplyTo   int64
}

// TagLister lo cumple un Provider que da todas las etiquetas de git, tengan versión o no: nombre → commit.
type TagLister interface {
	Tags(ctx context.Context) (map[string]string, error)
}

// HistoryReader lo cumple un Provider que sabe leer la historia de git desde tip: cada commit con sus padres. Sirve para
// saber con qué @N llegó lo de una rama fusionada.
type HistoryReader interface {
	History(ctx context.Context, tip string, fn func(sha string, parents []string)) error
}

// Comment.Kind posibles.
const (
	CommentIssue  = "issue"
	CommentReview = "review"
	CommentLine   = "line"
)

// Repo son los datos del repositorio que se muestran antes de migrar.
type Repo struct {
	FullName string
	URL      string
	Private  bool
}

// Provider es lo que el motor necesita de un origen. Cada método que lista entrega los elementos de uno en uno, del más antiguo al más
// nuevo, y se detiene si fn devuelve un error. Un límite de peticiones agotado se devuelve como *WaitError; un fallo que no se arregla
// reintentando (token malo, repositorio inexistente) como *PermanentError.
//
// Un Provider es de una migración: guarda el token en memoria y lo último que supo del límite de peticiones. No lo escribe en
// registros ni en mensajes de error.
type Provider interface {
	// Name es el nombre corto del origen: «github», «gitlab», «gitea» (también Forgejo) o «bitbucket».
	Name() string
	// Source es la clave del origen que se guarda en las tablas de importación, por ejemplo «github.com/dueño/repo».
	Source() string
	// CloneURL es la dirección https del repositorio: con ella se comprueba que un servidor propio no esté en la red interna.
	CloneURL() string
	// Describe comprueba que el repositorio existe y se puede leer.
	Describe(ctx context.Context) (Repo, error)
	Labels(ctx context.Context, fn func(Label) error) error
	Milestones(ctx context.Context, fn func(Milestone) error) error
	// Releases entrega las versiones con el commit de su tag ya resuelto.
	Releases(ctx context.Context, fn func(Release) error) error
	// PullRequests entrega los cerrados (unidos o no).
	PullRequests(ctx context.Context, fn func(PullRequest) error) error
	// Conversation lee los comentarios, las reseñas y los comentarios de línea de un pull request, del más antiguo al más nuevo.
	Conversation(ctx context.Context, number int) ([]Comment, error)
	// Requests es cuántas peticiones se hicieron.
	Requests() int
}

// WaitError dice que el origen pidió esperar (límite de peticiones) hasta Until. El trabajo se pospone y sigue donde se quedó.
type WaitError struct {
	Until   time.Time
	Message string
}

func (e *WaitError) Error() string { return e.Message }

// PermanentError es un fallo que reintentar no arregla.
type PermanentError struct {
	Code string // auth | notfound | invalid
	Msg  string
}

func (e *PermanentError) Error() string { return e.Msg }

// Códigos de PermanentError.
const (
	CodeAuth     = "auth"
	CodeNotFound = "notfound"
	CodeInvalid  = "invalid"
)

// Opener arma el Provider de una migración a partir de lo que escribió la persona. Base solo la usan las pruebas, para apuntar a un
// servidor falso.
type Opener func(repo, token, base string) (Provider, error)

var openers = map[string]Opener{}

// Register añade un origen. Lo llama el init de cada Provider.
func Register(name string, o Opener) { openers[name] = o }

// Open busca el origen por su nombre y lo arma.
func Open(name, repo, token, base string) (Provider, error) {
	o, ok := openers[name]
	if !ok {
		return nil, fmt.Errorf("migrate: no hay un origen llamado «%s»", name) // idioma: no, error interno
	}
	return o(repo, token, base)
}

// Providers lista los orígenes registrados.
func Providers() []string {
	out := make([]string, 0, len(openers))
	for n := range openers {
		out = append(out, n)
	}
	return out
}

// RepoRefer lo cumple un Provider cuyo repositorio, para volver a abrirse con Open, necesita más que el nombre (GitLab en una instalación
// propia lleva su dirección). Si no lo cumple, se guarda la clave del origen sin su dominio.
type RepoRefer interface{ RepoRef() string }

// CustomServer lo cumple un Provider que puede hablar con una instalación propia. ServerURL es su dirección, o vacío si es el servicio
// público. El servicio la valida con la política de direcciones de onboarding antes de conectarse: es el servidor de jighub quien hace
// la conexión.
type CustomServer interface{ ServerURL() string }

var qualifiers = map[string]func(server, repo string) (string, error){}

// RegisterServer añade el modo «servidor propio» a un origen: dado el servidor y el repositorio, devuelve el repositorio completo que
// entiende su Opener.
func RegisterServer(name string, q func(server, repo string) (string, error)) { qualifiers[name] = q }

// AcceptsServer dice si el origen admite una instalación propia.
func AcceptsServer(name string) bool { _, ok := qualifiers[name]; return ok }

// PullWord es cómo llama el origen a lo que se une: «pull request» o «merge request».
func PullWord(provider string) string {
	if provider == "gitlab" {
		return "merge request"
	}
	return "pull request"
}

// PieceTitleFor es PieceTitle con el vocabulario del origen.
func PieceTitleFor(provider, piece string) string {
	return PieceTitleForIn(textos.EntregaAES(), provider, piece)
}

// PieceTitleForIn es PieceTitleFor en el idioma de ctx.
func PieceTitleForIn(ctx context.Context, provider, piece string) string {
	if piece == PiecePulls {
		switch provider {
		case "gitlab":
			return textos.EntregaFPiezaMergesTodos.T(ctx)
		}
	}
	return PieceTitleIn(ctx, piece)
}

// ErrInvalidRepo se devuelve cuando lo escrito no es un repositorio de ese origen.
var ErrInvalidRepo = idioma.NuevoError(textos.EntregaFRepoNoEntiendo)

// IssueImporter lo cumple un Provider que sabe traer los issues del origen. La pieza «Issues» lo pide; si el origen no lo cumple, la
// pieza falla diciéndolo.
type IssueImporter interface {
	ImportIssues(ctx context.Context, env IssueEnv, progress func(IssueProgress)) (IssueProgress, error)
}

// IssueEnv es con lo que se guardan los issues.
type IssueEnv struct {
	// Check para la importación cuando quien migra ya no puede o la canceló.
	Check         func(context.Context) error
	Project       conv.Project
	IncludeClosed bool
	By            string
	// ByID es la cuenta de quien migra, a la que se cargan las imágenes que se copian; cero: no se copian.
	ByID uuid.UUID
	// Manager es el gestor de importación de issues (internal/issueimport), el mismo de «Importar issues».
	Manager *issueimport.Manager
}

// IssueProgress es el avance de la importación de issues.
type IssueProgress struct {
	Total     int
	Created   int
	Updated   int
	Unchanged int
	Failed    int
	Pictures  int                // imágenes del origen copiadas
	Files     int                // y adjuntos que no son imágenes
	Left      []issueimport.Left // lo que se intentó copiar y no entró
	Relations int                // padres, sub-issues y bloqueos anotados
	Omitted   []string           // lo que quedó fuera por un tope
	Skipped   int                // lo que el origen mezcla con los issues y se trae aparte (los pull requests de GitHub) o no se trae (los confidenciales de GitLab)
	// SkippedNote dice qué es Skipped cuando el origen lo sabe; vacío usa el texto de los pull requests.
	SkippedNote string
	Errors      []string
}
