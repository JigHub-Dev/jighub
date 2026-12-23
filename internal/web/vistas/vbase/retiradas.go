package vbase

import (
	"time"
)

// TakedownRow es una retirada en pantalla.
type TakedownRow struct {
	ID        string
	What      string
	Href      string
	Reason    string
	At        time.Time
	State     string
	Note      string // el motivo de la decisión sobre la apelación
	Appeal    string
	Appellant string // solo en la cola
	CanAppeal bool
}

// MyTakedownsVM es la lista de lo oculto o retirado de quien mira.
type MyTakedownsVM struct {
	Page
	Rows []TakedownRow
}

// OwnReportRow es un reporte visto por quien lo puso.
type OwnReportRow struct {
	What   string
	Href   string
	Reason string
	State  string
	At     time.Time
}

// MyReportsVM es la lista de reportes de quien mira.
type MyReportsVM struct {
	Page
	Rows []OwnReportRow
}
