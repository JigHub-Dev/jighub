package live

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// bucle es el bucle de una fila visto desde el flujo.
type bucle struct {
	id   uuid.UUID
	kick chan struct{}
}

func apunta(w *Watcher, jigdProject string) bucle {
	b := bucle{uuid.New(), make(chan struct{}, 1)}
	w.listen(store.Project{ID: b.id, JigdProject: jigdProject}, b.kick)
	return b
}

// despertado vacía lo pendiente de un bucle: si lo despertaron y si pidieron releer todo.
func (b bucle) despertado(w *Watcher) (kicked, full bool) {
	r := b.pedido(w)
	return r.despierto, r.reads == readAll
}

type pedido struct {
	despierto bool
	reads     reads
	look      bool
}

func (b bucle) pedido(w *Watcher) pedido {
	var out pedido
	select {
	case <-b.kick:
		out.despierto = true
	default:
	}
	got := w.take(b.id, true)
	out.reads, out.look = got.reads, got.look
	return out
}

// Un solo flujo para todos: cada evento despierta a los bucles de su proyecto (dos filas pueden seguir el mismo) y a ningún otro,
// pide solo lo que cambió, y un bucle que no atiende no frena a los demás.
func TestDeliverWakesOnlyTheProjectOfTheEvent(t *testing.T) {
	w := &Watcher{}
	a, a2, b := apunta(w, "a"), apunta(w, "a"), apunta(w, "b")
	check := func(caso string, want map[string]reads) {
		t.Helper()
		for name, x := range map[string]bucle{"a": a, "a2": a2, "b": b} {
			got := x.pedido(w)
			if got.reads != want[name] || got.despierto != (want[name] != 0) || got.look {
				t.Errorf("%s: %s = %+v, se esperaba %b", caso, name, got, want[name])
			}
		}
	}
	send := func(evs ...jigd.Event) {
		for _, ev := range evs {
			_ = w.deliver(ev)
		}
	}
	both := func(r reads) map[string]reads { return map[string]reads{"a": r, "a2": r} }
	send(jigd.Event{Project: "a", Type: "access"}, jigd.Event{Project: "ajeno", Type: "land_entered"}, jigd.Event{Type: "folder_started"},
		jigd.Event{Project: "a", Type: "folder_photo"}, jigd.Event{Project: "a", Type: "upload_started"}, jigd.Event{Project: "a", Type: "upload_ended"})
	check("nada que leer: ni la foto de un proyecto que nadie mira", nil)
	send(jigd.Event{Project: "a", Type: "note_added"}, jigd.Event{Project: "a", Type: "folder_started"}) // con un paso pendiente no se bloquea
	check("lo de cada evento, junto", both(readBoard|readFolders))
	send(jigd.Event{Project: "a", Type: "tipo_nuevo"}, jigd.Event{Project: "b", Type: "reset", Trunk: "principal"})
	check("lo que no se conoce y un reset lo piden todo", map[string]reads{"a": readAll, "a2": readAll, "b": readAll})
	send(jigd.Event{Type: "reset"})
	check("un reset sin proyecto relee todos", map[string]reads{"a": readAll, "a2": readAll, "b": readAll})
	w.stop(b.id)
	send(jigd.Event{Type: "reset"})
	check("un bucle que terminó ya no se apunta", both(readAll))

	w.Touch("a")
	a.pedido(w)
	a2.pedido(w)
	send(jigd.Event{Project: "a", Type: "folder_photo"})
	if got := a.pedido(w); !got.despierto || !got.look || got.reads != 0 {
		t.Errorf("con alguien mirando, la foto refresca la pantalla y nada más: %+v", got)
	}
}

// Lo que pasa en otro tronco no se pierde: pide leer los troncos, sus aprobaciones o lo que le toque.
func TestLosAvisosDeOtrosTroncosNoSePierden(t *testing.T) {
	for typ, want := range map[string]reads{
		"land_entered": readTrunks | readState, "verify_finished": readTrunks | readState, "incident_opened": readTrunks | readState,
		"tx_reverted": readTrunks | readState | readNotices, "revert_held": readTrunks, "approval_pending": readApprovals | readBoard,
		"approval_decided": readApprovals | readBoard | readState, "notice_created": readNotices, "reset": readAll, "tipo_nuevo": readAll,
	} {
		if got := readsFor(jigd.Event{Type: typ, Trunk: "v1", CheckSkipped: "x"}); got&want != want {
			t.Errorf("%s en otro tronco pide %b, falta algo de %b", typ, got, want)
		} else if got != readAll && got&(readVerify|readQueue|readDiary) != 0 {
			t.Errorf("%s en otro tronco lee cosas del principal: %b", typ, got)
		}
	}
}

type fichaFija struct{}

func (fichaFija) Token(context.Context, jigd.TokenRequest) (string, time.Time, error) {
	return "ficha", time.Now().Add(5 * time.Minute), nil
}

type respuesta struct {
	status int
	body   string
	tras   <-chan struct{} // si no es nil, no se contesta hasta que se cierre
}

// flujoDeJuguete contesta cada conexión con la siguiente respuesta de la lista (un 200 se cierra al terminar de escribirla; sin
// más respuestas, se queda abierto) y anota el Last-Event-ID de cada una.
func flujoDeJuguete(t *testing.T, respuestas []respuesta) (*jigd.Client, chan string) {
	t.Helper()
	var mu sync.Mutex
	cursors := make(chan string, 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		var next *respuesta
		if len(respuestas) > 0 {
			next, respuestas = &respuestas[0], respuestas[1:]
		}
		cursors <- r.Header.Get("Last-Event-ID")
		mu.Unlock()
		if next == nil {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "id: v3.ff\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if next.tras != nil {
			select {
			case <-next.tras:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(next.status)
		_, _ = io.WriteString(w, next.body)
	}))
	t.Cleanup(srv.Close)
	c, err := jigd.NewNet(jigd.NetConfig{URL: srv.URL, Auth: fichaFija{}})
	if err != nil {
		t.Fatal(err)
	}
	return c, cursors
}

func siguiente(t *testing.T, cursors chan string) string {
	t.Helper()
	select {
	case c := <-cursors:
		return c
	case <-time.After(20 * time.Second):
		t.Fatal("no volvió a conectar")
		return ""
	}
}

func aguarda(t *testing.T, caso string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(caso)
		}
	}
}

// Al conectar sin cursor cada proyecto relee su estado; tras un corte se retoma con el cursor, sin releer los callados; con un
// cursor que jig ya no admite se vuelve a empezar y todos releen.
func TestFollowAllResumesAndReloads(t *testing.T) {
	// El 503 y el 400 no se contestan hasta haber mirado lo que dejó la respuesta anterior: así nada depende de cuánto espere.
	mirado1, mirado2 := make(chan struct{}), make(chan struct{})
	c, cursors := flujoDeJuguete(t, []respuesta{
		{200, "id: v3.1\n\nid: v3.2\nevent: land_entered\ndata: {\"project\":\"a\",\"type\":\"land_entered\"}\n\n", nil},
		{503, "no", mirado1},
		{200, "id: v3.2\n\nid: v3.3\nevent: folder_started\ndata: {\"project\":\"a\",\"type\":\"folder_started\"}\n\n", nil},
		{400, `{"ok":false,"error":{"code":"InvalidArgument","message":"el cursor no sirve","details":{"reason":"cursor_unusable"}}}`, mirado2},
	})
	w := &Watcher{JD: c, StreamBackoff: time.Millisecond}
	a, quiet := apunta(w, "a"), apunta(w, "callado")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.followAll(ctx) }()
	defer func() { cancel(); <-done }()

	if got := siguiente(t, cursors); got != "" {
		t.Fatalf("la primera conexión no lleva cursor: %q", got)
	}
	if got := siguiente(t, cursors); got != "v3.2" { // la del 503
		t.Fatalf("retoma en %q", got)
	}
	if k, full := quiet.despertado(w); !k || !full {
		t.Fatalf("al conectar por primera vez todos releen: %v %v", k, full)
	}
	if k, full := a.despertado(w); !k || !full {
		t.Fatalf("a: %v %v", k, full)
	}
	close(mirado1)
	if got := siguiente(t, cursors); got != "v3.2" { // tras el 503 el cursor es el mismo
		t.Fatalf("retoma en %q", got)
	}
	if got := siguiente(t, cursors); got != "v3.3" { // la del cursor que no sirve
		t.Fatalf("retoma en %q", got)
	}
	if k, full := a.despertado(w); !k || full {
		t.Fatalf("lo de a lo despierta: %v %v", k, full)
	}
	if k, full := quiet.despertado(w); k || full {
		t.Fatalf("retomar no relee a los callados: %v %v", k, full)
	}
	close(mirado2)
	if got := siguiente(t, cursors); got != "" {
		t.Fatalf("con un cursor que no sirve se empieza de cero: %q", got)
	}
	aguarda(t, "perdido el cursor no releyeron", func() bool { return len(a.kick) == 1 && len(quiet.kick) == 1 })
	if !w.streaming.Load() {
		t.Fatal("el flujo está abierto")
	}
	for name, x := range map[string]bucle{"a": a, "callado": quiet} {
		if k, full := x.despertado(w); !k || !full {
			t.Fatalf("perdido el cursor, %s relee todo: %v %v", name, k, full)
		}
	}
}

type registro struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (r *registro) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Write(p)
}

func (r *registro) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.String()
}

// Con un jigd anterior a `all=1` se dice al conectar, como error y con lo que hay que hacer, y los bucles siguen sondeando.
func TestFollowAllSaysSoWhenJigdIsTooOld(t *testing.T) {
	old := respuesta{400, `{"ok":false,"error":{"code":"InvalidArgument","message":"falta el parámetro project"}}`, nil}
	c, cursors := flujoDeJuguete(t, []respuesta{old, old})
	out := &registro{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	defer slog.SetDefault(before)
	w := &Watcher{JD: c, StreamBackoff: time.Millisecond}
	a := apunta(w, "a")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.followAll(ctx) }()
	siguiente(t, cursors)
	siguiente(t, cursors)
	cancel()
	<-done
	if got := out.String(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "all=1, jig @224") || !strings.Contains(got, "actualizar jigd") {
		t.Fatalf("registro: %s", got)
	}
	if k, _ := a.despertado(w); k || w.streaming.Load() {
		t.Fatal("sin flujo no hay avisos ni se da por abierto")
	}
}
