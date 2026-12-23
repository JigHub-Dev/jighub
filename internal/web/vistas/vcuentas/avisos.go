package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// AvisosKind es un tipo de aviso inmediato con su interruptor de correo.
type AvisosKind struct {
	Kind  string
	Label string
	On    bool
}

// AvisosRow es un proyecto con el nivel de suscripción de la persona.
type AvisosRow struct {
	ID    string
	Name  string
	Level string
}

// AvisosVM es el dato de la pantalla de ajustes de avisos.
type AvisosVM struct {
	vbase.Page
	Email         string
	Immediate     bool
	Digest        string
	Projects      []AvisosRow
	Muted         []string
	MailOn        bool
	MailKinds     []AvisosKind
	Personal      []AvisosKind // lo dirigido a la persona: llega salvo que lo apague
	Pending       string       // dirección pedida y sin confirmar
	InstanceAdmin bool         // puede cambiar direcciones desde Administración, haya o no correo saliente
	Rejected      []string     // direcciones suyas que el servidor de correo rechaza: solo reciben los códigos de acceso
	QueueNew      bool         // avisar de trabajo nuevo en la cola de agentes
	Affected      bool         // avisar de propuestas que afectan a lo que mantiene
}
