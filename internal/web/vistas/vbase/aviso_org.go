package vbase

import (
	"time"
)

// OrgNoticeVM es el aviso en la presentación de la organización.
type OrgNoticeVM struct {
	Action string
	Text   string // el que está a la vista; vacío si no hay
	Until  time.Time
}
