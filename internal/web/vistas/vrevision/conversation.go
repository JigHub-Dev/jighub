package vrevision

import (
	"github.com/google/uuid"
	"jighub/internal/conv"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// NoticesVM es el dato de la página de avisos.
type NoticesVM struct {
	vbase.Page
	Items []NoticeItem
}

// NoticeItem es un aviso listo para pintar.
type NoticeItem struct {
	Kind    string
	From    string
	Project string
	Subject string
	Href    string
	Excerpt string
	At      time.Time
	Unread  bool
}

// HistoryVM es el dato de la página del historial de un comentario.
type HistoryVM struct {
	vbase.Page
	Revisions   []conv.Revision
	Author      string
	Description bool
	Deleted     bool // no hay versión vigente
	Hidden      bool // oculto por moderación: aquí solo llega quien modera
	Withheld    bool // quien mira no puede leer el texto anterior (conv.ReadsVersions): sin contenido
	EditedAt    time.Time
	DeletedBy   string
	DeletedAt   time.Time
	Back        string
	Where       string // dónde está la versión vigente: «el issue»
	BackLabel   string
	Purged      bool                          // lo borrado ya se eliminó: no queda texto
	CanPurge    bool                          // quien mira puede eliminar versiones
	Kept        bool                          // es de quien mira y algo no lo puede eliminar por ahora (conv.PurgeRight)
	Right       conv.PurgeRight               // qué versiones puede eliminar (Allows)
	Pending     map[string]vbase.PendingPurge // eliminaciones pedidas, por objetivo (conv.VersionTarget)
	Comment     uuid.UUID
	ReportHref  string // es de quien mira y otra persona lo tocó: reportarlo
	Ask         string // a dónde preguntar por ello (askAbout)
	Transferred bool   // llegó de otro proyecto: allí quedan las versiones de antes del traslado
	Action      string // prefijo del formulario de cada versión
}
