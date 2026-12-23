package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// PhoneDevice es un dispositivo en la pantalla.
type PhoneDevice struct {
	ID, Name, Print          string
	Created                  time.Time
	Broken, Review, Mentions bool
	Questions, AgentStuck    bool
	SwarmStall, Limits       bool
	AgentIdle, QueueDrained  bool
	ShowText                 bool
	QuietFrom, QuietTo, TZ   string
	// NoSession: sin sesión viva en ese navegador no recibe.
	NoSession bool
}

// PhoneVM es la pantalla Ajustes → Teléfono. Sin Key los avisos están apagados.
type PhoneVM struct {
	vbase.Page
	Key     string
	Devices []PhoneDevice
}
