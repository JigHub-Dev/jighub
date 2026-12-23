package vadmin

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// AdminBackupsVM es la página.
type AdminBackupsVM struct {
	vbase.Page
	Known     bool      // hay carpeta de estado
	Last      time.Time // cero: no consta ningún respaldo completo
	Size      string    // vacío: sin dato
	Checked   bool
	RestoreOK time.Time // última restauración de prueba buena (solo el servidor con systemd)
	// La última pasada de verificar.sh; VerifiedAt cero: no consta ninguna.
	VerifiedAt   time.Time
	VerifiedOK   bool
	VerifyReason string // por qué no salió bien, ya limpio
	// Lo que además mira el correo a la administración (internal/salud).
	Late, Failed, RestoreFailed bool
	OffsiteFailed               bool     // la última copia fuera de la máquina falló
	Room                        string   // lo que dice el respaldo del sitio que le queda; vacío: hay sitio
	Notes                       []string // lo que va mal o está a medias
	CanAsk                      bool
	NoAsk                       bool // este despliegue no recoge pedidos
}
