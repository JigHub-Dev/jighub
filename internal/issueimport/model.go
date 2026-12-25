package issueimport

import (
	"context"
	"time"

	"jighub/internal/issues"
)

// Orígenes que se saben importar.
const (
	KindGitHub = "github"
	KindGitLab = "gitlab"
)

// Origin describe de dónde viene lo importado: lo que la web y los textos importados dicen del origen.
type Origin struct {
	Kind string // github | gitlab | gitea
	Name string // GitHub | GitLab
	// Repo es el repositorio o proyecto como se escribe en el formulario (dueño/repo, grupo/subgrupo/proyecto).
	Repo string
	// Server es la dirección del servidor (solo GitLab; vacío en GitHub).
	Server string
	// Source es la clave del origen que se guarda en issue_imports: en minúsculas, sin esquema (github.com/dueño/repo).
	Source string
	// Label es lo mismo como se muestra en la nota al pie, antes del #N.
	Label string
	// UserURL es la página de una cuenta en el origen.
	UserURL func(login string) string
	// IssueURL es la dirección de un issue cuando el origen no la dio.
	IssueURL func(number int) string
}

// AuthorName es cómo se muestra en jighub quien escribió algo en el origen: sin cuenta aquí, con el prefijo de su origen.
func (o Origin) AuthorName(login string) string {
	if login == "" {
		return o.Name
	}
	return o.Kind + ":" + login
}

// Issue es un issue de origen en el modelo neutro: lo que sea propio de GitHub o de GitLab ya está traducido.
type Issue struct {
	Number    int
	Title     string
	Body      string
	Open      bool
	Reason    string // issues.Resolved | issues.NotPlanned (si está cerrado)
	URL       string
	Author    string // login, vacío si el origen no lo dice
	ClosedBy  string
	Labels    []issues.ImportLabel
	Milestone *issues.ImportMilestone
	// Type es el nombre del tipo de issue tal como lo dice el origen; vacío si no tiene.
	Type      string
	Assignees []string
	// Due es la fecha límite, AAAA-MM-DD; vacía si no tiene.
	Due string
	// Estimate es la estimación en puntos (el peso de GitLab); nil, sin estimar.
	Estimate *int32
	// Locked dice que en el origen la conversación está bloqueada; LockReason es uno de issues.LockReasons.
	Locked     bool
	LockReason string
	// Comments es cuántos comentarios de personas dice el origen que tiene.
	Comments  int
	CreatedAt time.Time
	UpdatedAt time.Time
	ClosedAt  *time.Time
	// Reactions son los recuentos de la descripción (reactions.go).
	Reactions Reactions
	// Skipped marca lo que no se importa: un pull request de GitHub, un issue confidencial de GitLab.
	Skipped bool
	// over dice que alguna de sus listas (etiquetas, asignados, adjuntos) pasaba de maxNested.
	over bool
	// rel es lo que el listado dice para pedir sus relaciones (relaciones.go).
	rel linkHint
	// csv es la fila de un archivo CSV (csv.go); nil en los demás orígenes.
	csv *csvRow
}

// Comment es un comentario de origen.
type Comment struct {
	ID        int64
	Body      string
	URL       string
	Author    string
	CreatedAt time.Time
	Reactions Reactions
	// over dice que sus adjuntos pasaban de maxNested.
	over bool
}

// Provider es un origen del que se importa. Es de una importación: guarda su token y lo último que supo del límite.
type Provider interface {
	Origin() Origin
	Authenticated() bool
	// Requests es cuántas peticiones se hicieron.
	Requests() int
	// Limits son los topes de la importación y Oversized cuántos elementos se saltaron por tamaño.
	Limits() Limits
	Oversized() int
	// Check comprueba que el repositorio existe y se puede leer.
	Check(ctx context.Context) error
	// Count cuenta los issues solo para mostrar el avance. Si no se puede devuelve 0: el avance se muestra sin total.
	Count(ctx context.Context, includeClosed bool) int
	// Issues recorre los issues, del más antiguo al más nuevo, y llama a fn con cada uno. Los que no se importan
	// (Skipped) se entregan igual para que quien llama los cuente.
	Issues(ctx context.Context, includeClosed bool, fn func(Issue) error) error
	// Comments lee los comentarios de un issue, del más antiguo al más nuevo, sin los que escribe el sistema. Si no caben todos,
	// devuelve los primeros y un error ErrLimit.
	Comments(ctx context.Context, i Issue) ([]Comment, error)
}
