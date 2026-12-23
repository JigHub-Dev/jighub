package vrevision

import (
	"fmt"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// QueueView es la cola de land ya preparada para dibujarla.
type QueueView struct {
	Running *QueueRunningVM
	Waiting []QueueWaitingVM
	Batches []QueueBatchVM
	Stats   QueueStats
}

// QueueRunningVM es el lote que se une ahora.
type QueueRunningVM struct {
	ID      int64
	Phase   string
	Count   int
	Elapsed string
	Stuck   bool
	Members []jigd.BatchMember
}

// QueueWaitingVM es un land que espera su turno; Pos empieza en 1.
type QueueWaitingVM struct {
	jigd.QueueWaiting
	Pos    int
	Waited string
	Stuck  bool
}

// QueueProblem es un miembro de un lote que no entró (o ya estaba), con la razón en una frase.
type QueueProblem struct {
	Agent   string
	Task    string
	Outcome string
	Why     string
}

// QueueBatchVM es un lote cerrado.
type QueueBatchVM struct {
	jigd.QueueBatch
	Anchor   string
	Took     string
	At       time.Time
	Clean    bool
	Problems []QueueProblem
}

// QueueStats resume los lotes cerrados que hay en `recent`.
type QueueStats struct {
	N         int // lotes contados
	Clean     int // entraron sin que ningún miembro chocara, fallara o fuera rechazado
	WithClash int // lotes con al menos un miembro que chocó
	ClashPct  int
	Median    string // duración mediana; "" si no hay lotes
}

// QueueVM es el dato de la pantalla Cola.
type QueueVM struct {
	vbase.Page
	Outsider bool
	Has      bool // jigd respondió a `queue`
	QueueView
	StuckAfter string
}

func BatchAnchor(id int64) string { return "lote-" + strconv.FormatInt(id, 10) }

// fmtMs es fmtDur para lapsos cortos: los lotes duran milisegundos o pocos segundos.
func FmtMs(ms int64) string {
	switch {
	case ms < 0:
		ms = 0
		fallthrough
	case ms < 1000:
		return strconv.FormatInt(ms, 10) + " ms"
	case ms < 10000:
		return fmt.Sprintf("%d,%d s", ms/1000, ms%1000/100)
	}
	return vbase.FmtDur(ms)
}
