package vbase

// ManualBadgesVM son las insignias que se publican a mano, en los ajustes del proyecto.
type ManualBadgesVM struct {
	Base   string // ruta del proyecto
	Public bool
	KeyAt  string // cuándo se creó la clave; vacío, no hay
	Rows   []ManualBadgeRow
}

// ManualBadgeRow es una de ellas.
type ManualBadgeRow struct {
	Key, Title, Markdown string
	Published            bool
}
