package tope

import (
	"errors"
	"net/http"
	"time"
)

// Lo que se manda a un cliente lleva un plazo que se renueva en cada escritura: quien no avanza, o lee a gotas, se corta, y con
// ello se libera lo que la petición tuviera apartado. Una descarga grande y sana no tiene por qué caber en un plazo fijo.
var (
	SendStall         = 30 * time.Second // lo más que dura una escritura sin terminar
	SendGrace         = 30 * time.Second // espera acumulada que se perdona antes de exigir ritmo
	SendTotal         = 2 * time.Hour    // tope de una respuesta que no es un flujo de eventos
	SendIdle          = 5 * time.Minute  // lo que puede tardar el servidor en preparar el trozo siguiente
	SendMinRate int64 = 32 << 10         // bytes por segundo, contando solo el tiempo esperando al cliente
)

const sendChunk = 32 << 10

// ErrSlowClient es un cliente que no recibe al ritmo mínimo.
var ErrSlowClient = errors.New("el cliente recibe demasiado despacio") // idioma: no

// Sender escribe una respuesta renovando el plazo de escritura de la conexión.
type Sender struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	stream  bool // flujo de eventos: solo se exige que cada escritura termine; entre ellas puede callar lo que quiera
	start   time.Time
	blocked time.Duration // tiempo esperando al cliente
	n       int64
	err     error
}

// NewSender envuelve las escrituras de w.
func NewSender(w http.ResponseWriter, stream bool) *Sender {
	return &Sender{w: w, rc: http.NewResponseController(w), stream: stream, start: time.Now()}
}

func (s *Sender) Write(b []byte) (n int, err error) {
	for {
		chunk := b[:min(len(b), sendChunk)]
		err = s.step(func() error {
			m, err := s.w.Write(chunk)
			n += m
			s.n += int64(m)
			return err
		})
		if b = b[len(chunk):]; err != nil || len(b) == 0 {
			return n, err
		}
	}
}

// Flush vacía lo pendiente con el mismo plazo.
func (s *Sender) Flush() error {
	return s.step(func() error {
		if err := s.rc.Flush(); !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		return nil // quien no sabe vaciar no ha fallado
	})
}

// step hace una escritura con su plazo. Un fallo se queda: lo que venga después no espera otra vez.
func (s *Sender) step(do func() error) error {
	if s.err != nil {
		return s.err
	}
	now := time.Now()
	left := SendStall
	if !s.stream {
		earned := SendGrace + time.Duration(float64(s.n)/float64(SendMinRate)*float64(time.Second))
		left = min(left, earned-s.blocked, s.start.Add(SendTotal).Sub(now))
	}
	if left <= 0 {
		s.err = ErrSlowClient
		_ = s.rc.SetWriteDeadline(now) // que la conexión se corte, también al vaciar lo que quede
		return s.err
	}
	_ = s.rc.SetWriteDeadline(now.Add(left)) // una respuesta grabada (pruebas) no lo admite
	if err := do(); err != nil {
		s.err = err
		return err
	}
	end := time.Now()
	s.blocked += end.Sub(now)
	var idle time.Time // cero: sin plazo
	if !s.stream {
		idle = end.Add(min(SendIdle, s.start.Add(SendTotal).Sub(end)))
	}
	_ = s.rc.SetWriteDeadline(idle)
	return nil
}
