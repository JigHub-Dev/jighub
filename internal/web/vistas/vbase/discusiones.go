package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// CatVM es una categoría de discusiones.
type CatVM struct {
	Slug, Name, Help, Kind string
}

// DiscussionVM es una discusión con su conversación.
type DiscussionVM struct {
	Page
	Ref         ProjectRef
	D           store.Discussion
	Cat         store.DiscussionCategory
	CV          ChangeVM // lo que reutilizan las piezas de conversación (hilos, comentarios, reacciones)
	DescHTML    string
	DescRaw     string
	AuthorHref  string
	AuthorAgent bool
	Base        string
	AnswerID    string
	IsQuestion  bool
	LoggedIn    bool
	CanReply    bool
	CanManage   bool // autor o quien modera: cerrar y marcar respuesta
	CanModerate bool
	Locked      bool
	Closed      bool
	Back        string
	// Discusiones avanzadas (discusiones_avanzadas.go).
	Votes         int
	Voted         bool
	CanVote       bool
	VoteCounts    map[string]int
	VoteMine      map[string]bool
	Poll          *PollVM
	Converted     int // número del issue en que se convirtió; 0 si no
	ConvertedHref string
	CanConvert    bool
	CanReopen     bool   // false: bloqueada, o la cerró otra persona (D36)
	Sub           string // conv.SubSubscribed, conv.SubMuted o "" (discusiones_seguir.go)
	SubWhy        []string
	FollowsCat    bool // sigue las discusiones nuevas de su categoría (discusiones_temas.go)
	FollowsLabels map[uuid.UUID]bool
	Saved         bool // quien mira la tiene guardada para después (para_despues.go)
	// Etiquetas (discusiones_etiquetas.go).
	Labels    []labels.Label // puestas a esta discusión
	Available []labels.Label // las que se pueden poner todavía
	CanLabel  bool
	// Cambiar de categoría y el issue del que salió (convertir_discusion.go).
	FromIssue     int
	FromIssueHref string // vacío si los issues están apagados
	MoveTo        []CatVM
	// La versión que anuncia (versiones_discusion.go); vacíos si no anuncia ninguna que quien mira pueda ver.
	ReleaseTag, ReleaseHref string
	CloseReason             string // motivo de cierre como se lee; "" abierta o sin motivo
	// La original de una duplicada; vacíos si quien mira no la puede ver.
	OriginalName, OriginalHref string
	// Traslado a otro proyecto (discusiones_trasladar.go).
	Transfer issues.TransferInfo
	Targets  []TransferTarget
	Welcome  *Welcome // solo para quien abrió esta, si es lo primero suyo (saludo.go)
}
