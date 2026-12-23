package notify

// Fallos seguidos al enviar. Se llevan en memoria: dicen si este proceso está consiguiendo entregar correo.

import (
	"errors"
	"sync"
	"time"

	"jighub/internal/secretos"
)

type salidaCorreo struct {
	mu     sync.Mutex
	fallos int
	desde  time.Time
}

// Copia da un Mailer para una pasada: se le pueden cambiar Status y Transport sin tocar este, y los fallos de envío se
// siguen contando aquí.
func (m *Mailer) Copia() *Mailer {
	return &Mailer{Resummarize: m.Resummarize, Q: m.Q, Cfg: m.Cfg, Transport: m.Transport, Now: m.Now, Subject: m.Subject, Status: m.Status, origen: m}
}

func (m *Mailer) estadoSalida() *salidaCorreo {
	if m.origen != nil {
		return &m.origen.salida
	}
	return &m.salida
}

// anotarSalida cuenta lo que dijo el transporte. Una dirección rechazada no dice nada de si el correo sale: el servidor
// contestó.
func (m *Mailer) anotarSalida(err error) {
	if errors.Is(err, ErrRechazada) {
		return
	}
	e := m.estadoSalida()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err == nil {
		e.fallos, e.desde = 0, time.Time{}
		return
	}
	if e.fallos == 0 {
		e.desde = m.now()
	}
	e.fallos++
}

// DeliverWithoutDatabase manda un correo sin tocar la base: ni cupo, ni supresiones, ni reintentos. Solo para avisar de que
// la base está caída.
func (m *Mailer) DeliverWithoutDatabase(to, subject, body string) error {
	if !m.Cfg.Enabled() || m.Transport == nil {
		return ErrMailOff
	}
	err := m.Transport(to, secretos.TaparPropios(subject), secretos.TaparPropios(body), "", "")
	m.anotarSalida(err)
	return err
}

// Failing da los envíos seguidos que han fallado y desde cuándo (0: ninguno).
func (m *Mailer) Failing() (int, time.Time) {
	e := m.estadoSalida()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.fallos, e.desde
}
