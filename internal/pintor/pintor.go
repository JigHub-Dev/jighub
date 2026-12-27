// Package pintor pinta texto ajeno en un proceso aparte («jighub pintar»): markdown, HTML, cuadernos y código resaltado. Un
// texto que agote la memoria o el procesador mata a ese proceso y a ninguno más. Por lo mismo decodifica ahí las imágenes WebP y
// GIF que se suben (internal/imaging).
//
// Cada paquete que pinta registra sus operaciones (Register) y las pide con Do. Sin pintor instalado (en el hijo y en las
// pruebas de ese paquete) Do llama a la función directamente; el servidor lo instala al arrancar (Start, Install).
package pintor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

var (
	// ErrNotPainted es un texto que el pintor no pudo pintar dentro de sus límites. Se recuerda (cpuKept si fue por procesador).
	ErrNotPainted = errors.New("pintor: no se pudo mostrar con formato") // idioma: no: registro o mensaje para quien opera
	// ErrBusy es que no hubo hueco a tiempo: el mismo texto puede salir bien después.
	ErrBusy = errors.New("pintor: ocupado")
)

type request struct {
	Op        string
	Opts, Src []byte
	CPU       time.Duration // procesador que puede gastar esta pintada
	Cut       time.Duration // tope de quien pide, si es menor (visita sin sesión): corta la pintada, no cambia lo que se pinta
	NoMath    bool          // sin dibujar las fórmulas (MathOff): a una visita sin sesión no le caben
}

type response struct {
	Out     []byte
	Err     string        // la operación falló sin romper nada
	NoStore bool          // salió a medias por falta de hueco: no se recuerda
	Keep    time.Duration // salió a medias por tiempo: cuánto se recuerda (0: sin plazo)
	// Unpaintable: la operación devolvió ErrNotPainted porque el texto pasa uno de sus topes. Se recuerda como fallido.
	Unpaintable bool
	Recycle     bool // el hijo pide que no le manden más
}

var handlers = map[string]func(opts, src []byte) (response, error){}

// Register da a una operación su función. Se llama desde un init. Un resultado cuyo Degraded() sea cierto no se recuerda; uno
// cuyo Lasts() no sea cero, solo ese tiempo: lo que le faltó fue por tiempo, y repetirlo en bucle no lo arregla.
func Register[O, R any](op string, f func(src []byte, opts O) (R, error)) {
	handlers[op] = func(ob, src []byte) (res response, err error) {
		var o O
		if err := decode(ob, &o); err != nil {
			return res, err
		}
		r, err := f(src, o)
		if err != nil {
			return res, err
		}
		if d, ok := any(r).(interface{ Degraded() bool }); ok {
			res.NoStore = d.Degraded()
		}
		if d, ok := any(r).(interface{ Lasts() time.Duration }); ok {
			res.Keep = d.Lasts()
		}
		res.Out, err = encode(r)
		return res, err
	}
}

var ownCPU = map[string]time.Duration{}

// CPU da a op al menos d de procesador, también donde una pintada corriente tiene menos. Se llama desde un init.
func CPU(op string, d time.Duration) { ownCPU[op] = d }

var active atomic.Pointer[Pool]

var warmups []func()

// OnStart deja algo que el proceso pintor hace al arrancar (cargar lo que la primera pintada tendría que esperar). Se llama desde
// un init.
func OnStart(f func()) { warmups = append(warmups, f) }

// Install manda desde ahora todo lo que se pinte a ese grupo de procesos. Con nil se vuelve a pintar aquí.
func Install(p *Pool) { active.Store(p) }

// Active dice si hay un pintor aparte.
func Active() bool { return active.Load() != nil }

// Spent dice si quien pide es una visita sin sesión que ya gastó su rato de pintor: lo que aún no esté pintado le sale sin
// pintar (ErrBusy).
func Spent(ctx context.Context) bool {
	p := active.Load()
	return p != nil && p.anons.Spent(ctx)
}

// Do ejecuta la operación en el pintor; sin pintor, llama a local. ctx dice de quién es (ver tope.Who) para repartir los huecos.
func Do[O, R any](ctx context.Context, op string, src []byte, opts O, local func() (R, error)) (R, error) {
	p := active.Load()
	if p == nil {
		return local()
	}
	var zero, r R
	ob, err := encode(opts)
	if err != nil {
		return zero, err
	}
	out, err := p.call(ctx, request{Op: op, Opts: ob, Src: src})
	if err != nil {
		return zero, err
	}
	if err := decode(out, &r); err != nil {
		return zero, err
	}
	return r, nil
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(v)
	return b.Bytes(), err
}

func decode(b []byte, v any) error { return gob.NewDecoder(bytes.NewReader(b)).Decode(v) }

// Un mensaje es su largo (4 bytes) y su contenido.
func writeFrame(w io.Writer, v any) error {
	b, err := encode(v)
	if err != nil {
		return err
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readFrame(r io.Reader, limit int, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := int(binary.BigEndian.Uint32(n[:]))
	if size > limit {
		return fmt.Errorf("mensaje de %d bytes: pasa del tope", size) // idioma: no: registro o mensaje para quien opera
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return decode(b, v)
}
