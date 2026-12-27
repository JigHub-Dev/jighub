package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

// memberKinds son las clases del Hub que el flujo en vivo solo anuncia a los miembros.
var memberKinds = []notify.Kind{notify.KindApproval, notify.KindDecision, notify.KindDeployment, notify.KindTaskHold, notify.KindTaskFailed,
	notify.KindStall, notify.KindStallOver}

// eventsSSE es la capa de eventos hacia el navegador: Server-Sent Events con cursor. Hoy las señales las produce el Watcher
// (sondeo de jigd); el día que jig entregue eventos con cursor (P4.1) cambia el origen y este endpoint no se toca.
//
//   - Cada evento durable lleva `id:` (el id de la tabla events) y sale sin nombre (evento `message`): el tipo (land, incidente,
//     aprobacion…) va en los datos, así el navegador no tiene que conocer la lista de tipos. Al reconectar, el navegador manda
//     Last-Event-ID y el servidor reenvía lo que se perdió (hasta 200 eventos).
//   - Los cambios de estado (verde, carpetas, incidente) salen como `event: estado` sin `id`: no se repiten al reconectar,
//     la página vuelve a pedir su franja.
//   - No lleva títulos ni cuerpos (el enjambre de un proyecto público es privado para un anónimo): solo `tipo` y `tx` (@N).
func (s *Server) eventsSSE(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if s.vivo.bus == nil {
		http.Error(w, textos.EnjambreAgentesVivoSinConectar.T(r.Context()), http.StatusServiceUnavailable)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, textos.EnjambreAgentesVivoSinEventos.T(r.Context()), http.StatusInternalServerError)
		return
	}
	release, ok := s.streamSlot(w, r)
	if !ok {
		return
	}
	defer release()
	ctx, fin := s.liveContext(r.Context())
	defer fin()
	p := ref.Project
	s.touch(ref)
	sseHeaders(w)

	ch, cancel := s.vivo.bus.Subscribe(p.ID)
	defer cancel()
	last, _ := strconv.ParseInt(vbase.FirstNonEmpty(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("cursor")), 10, 64)
	if last == 0 {
		// Sin cursor: empieza desde ahora (no reenvía la historia entera).
		last, _ = s.q.MaxEventID(ctx, &p.ID)
		if last > 0 {
			// El cursor de partida: quien aún no recibió ningún evento también reconecta (a otra instancia) sin saltarse ninguno.
			fmt.Fprintf(w, "id: %d\n", last)
		}
	}
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()
	view := s.liveView(r, p)
	replay := func() {
		if !view.Allowed() {
			return
		}
		// Lo que solo anota el feed es para quien sondea la API: la web en vivo no lo anuncia. El aviso de un filtro guardado es
		// de una sola persona, y los de fallos de dependencias, de quien puede entrar cambios: este flujo lo lee quien puede
		// leer el código, así que no se cuentan aquí.
		skip := append(webhooks.FeedOnlyKinds(), string(notify.KindFilter), string(notify.KindLeak), string(notify.KindDependency), string(notify.KindDue))
		evs, err := s.q.ListEventsAfter(ctx, store.ListEventsAfterParams{ProjectID: &p.ID, AfterID: last, SkipKinds: skip, MaxRows: 200})
		if err != nil {
			return
		}
		for _, ev := range evs {
			if !view.member && slices.Contains(memberKinds, notify.Kind(ev.Kind)) {
				last = ev.ID // a quien no es miembro no se le anuncia que hay una aprobación, un despliegue ni un atasco
				continue
			}
			var tx uint64
			if ev.Tx != nil {
				tx = uint64(*ev.Tx)
			}
			writeSSE(w, ev.ID, ev.Kind, tx)
			last = ev.ID
		}
		fl.Flush()
	}
	replay()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	check := time.NewTicker(s.streams.ttl() + 100*time.Millisecond) // sin señales también se nota que perdió el permiso
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			s.bye(w, fl.Flush)
			return
		case <-check.C:
			if !view.Allowed() {
				return
			}
		case <-beat.C:
			if !view.Allowed() {
				return
			}
			fmt.Fprint(w, ": latido\n\n")
			fl.Flush()
		case sg := <-ch:
			if !view.Allowed() {
				return
			}
			if sg.Cursor == 0 {
				writeSSE(w, 0, sg.Kind, sg.Tx)
				fl.Flush()
				continue
			}
			if sg.Cursor > last {
				replay() // reenvía en orden y sin huecos
			}
		}
	}
}

// sseHeaders abre la respuesta como flujo de eventos: sin caché ni búfer de proxy (nginx) y con el código 200 ya enviado.
func sseHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
}

// writeSSE escribe un evento. id 0 = cambio de estado (`event: estado`, sin id); con id es un evento durable (sin nombre).
func writeSSE(w http.ResponseWriter, id int64, kind string, tx uint64) {
	data, _ := json.Marshal(map[string]any{"tipo": kind, "tx": tx})
	if id > 0 {
		fmt.Fprintf(w, "id: %d\n", id)
	} else {
		fmt.Fprint(w, "event: estado\n")
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
}
