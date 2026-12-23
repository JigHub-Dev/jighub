package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/marca"
	"jighub/internal/push"
	"jighub/internal/store"
)

// jighub en el teléfono (docs/diseno/telefono.md): lo que pide el navegador para instalarse, el alta del dispositivo y
// Ajustes → Teléfono. Cada persona ve y cambia solo sus dispositivos.

// pwaFiles es lo que escribe la parte del teléfono (internal/web/pwa): se sirve sin sesión y no lleva datos de nadie. Los
// iconos no están aquí: salen del dibujo de internal/marca.
//
//go:embed pwa/sw.js pwa/manifest.webmanifest
var pwaFiles embed.FS

const (
	phonePath        = "/ajustes/telefono"
	phoneTestsPerMin = 5
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /sw.js", pwaFile("sw.js", "text/javascript; charset=utf-8", "no-cache"))
		g.HandleFunc("GET /manifest.webmanifest", pwaFile("manifest.webmanifest", "application/manifest+json", "public, max-age=3600"))
		for _, name := range []string{"icono-192.png", "icono-512.png", "icono-maskable-512.png", "apple-touch-icon.png", "logo-correo.png"} {
			g.HandleFunc("GET /pwa/"+name, brandFile(name, "image/png"))
		}
		g.HandleFunc("GET /pwa/favicon.svg", brandFile("favicon.svg", "image/svg+xml"))
		g.HandleFunc("GET /favicon.ico", brandFile("favicon.ico", "image/x-icon"))
		g.HandleFunc("GET /push/clave", s.pushKey)
		g.HandleFunc("POST /push/dispositivo", s.pushRegister)
		g.HandleFunc("GET "+phonePath, s.acct(s.phoneView))
		g.HandleFunc("POST "+phonePath+"/{id}", s.acct(s.phoneUpdate))
		g.HandleFunc("POST "+phonePath+"/{id}/quitar", s.acct(s.phoneRemove))
		tests := newWindowLimiter(phoneTestsPerMin, time.Minute)
		g.HandleFunc("POST "+phonePath+"/{id}/probar", s.acct(func(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
			s.phoneTest(w, r, u, tests)
		}))
	})
}

func pwaFile(name, contentType, cache string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := pwaFiles.ReadFile("pwa/" + name)
		if err != nil {
			http.Error(w, "no encontrado", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", cache)
		_, _ = w.Write(b)
	}
}

// brandFile sirve una imagen del logo.
func brandFile(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "public, max-age=86400")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		_, _ = w.Write(marca.Files()[name])
	}
}

// Push son los avisos al teléfono; nil si están apagados (JIGHUB_PUSH).
func (s *Server) Push() *push.Service { return s.push }

func (s *Server) pushError(w http.ResponseWriter, status int, msg string) {
	s.writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) pushKey(w http.ResponseWriter, _ *http.Request) {
	if s.push == nil {
		s.pushError(w, http.StatusNotFound, "Los avisos en el teléfono están apagados.")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"clave": s.push.PublicKey()})
}

// pushRegister apunta el navegador de la sesión. Sus respuestas son las que espera web/src/js/push.js: 204, 400, 404, 409 y,
// para el reatado automático de uno que la cuenta no tiene, 410.
func (s *Server) pushRegister(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		s.pushError(w, http.StatusNotFound, "Los avisos en el teléfono están apagados.")
		return
	}
	u, ok := s.currentUser(r)
	if !ok {
		s.pushError(w, http.StatusUnauthorized, "Entra en jighub para activar los avisos.")
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
		P256dh   string `json:"p256dh"`
		Auth     string `json:"auth"`
		TZ       string `json:"tz"`
		Nombre   string `json:"nombre"`
		Reatar   bool   `json:"reatar"`
		Anterior string `json:"anterior"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		s.pushError(w, http.StatusBadRequest, "No entendimos la suscripción.")
		return
	}
	err := s.push.Register(r.Context(), u.ID, auth.SessionHash(sessionToken(r)), push.Registration{
		Endpoint: in.Endpoint, P256dh: in.P256dh, Auth: in.Auth, TZ: in.TZ, Name: in.Nombre, Reattach: in.Reatar, Previous: in.Anterior})
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, push.ErrDevice):
		s.pushError(w, http.StatusBadRequest, "No se admite el servicio de avisos de este navegador.")
	case errors.Is(err, push.ErrLimit):
		s.pushError(w, http.StatusConflict, "Ya tienes 10 dispositivos con avisos.")
	case errors.Is(err, push.ErrUnknown):
		s.pushError(w, http.StatusGone, "Este dispositivo no está en tu lista.")
	default:
		slog.ErrorContext(r.Context(), "push: no se pudo apuntar un dispositivo", "usuario", u.Handle, "error", err)
		s.pushError(w, http.StatusInternalServerError, "No se pudo activar.")
	}
}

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
	Page
	Key     string
	Devices []PhoneDevice
}

func (s *Server) phoneView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	vm := PhoneVM{Page: s.pageFor(w, r, u, "Teléfono", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Teléfono"})}
	if s.push != nil {
		vm.Key = s.push.PublicKey()
		list, err := s.push.Devices(r.Context(), u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus dispositivos", err.Error())
			return
		}
		for _, row := range list {
			d := row.PushDevice
			vm.Devices = append(vm.Devices, PhoneDevice{ID: d.ID.String(), Name: d.Name, Print: push.Fingerprint(d.Endpoint),
				Created: d.CreatedAt.Time, Broken: d.Broken, Review: d.Review, Mentions: d.Mentions, ShowText: d.ShowText,
				Questions: d.Questions, AgentStuck: d.AgentStuck, SwarmStall: d.SwarmStall, Limits: d.Limits, AgentIdle: d.AgentIdle,
				QueueDrained: d.QueueDrained,
				QuietFrom:    clockText(d.QuietFrom), QuietTo: clockText(d.QuietTo), TZ: d.Tz, NoSession: !row.Live})
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, phonePage(vm))
}

// clockText pasa minutos desde las 00:00 a «HH:MM», lo que pide un <input type="time">.
func clockText(m *int16) string {
	if m == nil {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", *m/60, *m%60)
}

// quietHours lee las dos horas de silencio del formulario; vacías las dos, ninguna.
func quietHours(from, to string) (*int16, *int16, error) {
	if from == "" && to == "" {
		return nil, nil, nil
	}
	parse := func(v string) (*int16, error) {
		t, err := time.Parse("15:04", strings.TrimSpace(v))
		if err != nil {
			return nil, errString("Pon las dos horas de silencio o deja las dos vacías.")
		}
		m := int16(t.Hour()*60 + t.Minute())
		return &m, nil
	}
	a, err := parse(from)
	if err != nil {
		return nil, nil, err
	}
	b, err := parse(to)
	if err != nil {
		return nil, nil, err
	}
	if *a == *b {
		return nil, nil, errString("Las horas de silencio no pueden empezar y terminar a la vez.")
	}
	return a, b, nil
}

// phoneDeviceID lee el {id}; con los avisos apagados o un id que no lo es, no hay página.
func (s *Server) phoneDeviceID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.push == nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	return id, true
}

func phoneErr(err error) error {
	if errors.Is(err, push.ErrNotFound) {
		return errString("Ese dispositivo ya no está en tu lista.")
	}
	return err
}

func (s *Server) phoneUpdate(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	id, ok := s.phoneDeviceID(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	from, to, err := quietHours(formVal(r, "desde"), formVal(r, "hasta"))
	if err == nil {
		err = phoneErr(s.push.Update(r.Context(), u.ID, id, push.Prefs{Broken: formVal(r, "rotos") != "", Review: formVal(r, "revision") != "",
			Mentions: formVal(r, "menciones") != "", Questions: formVal(r, "preguntas") != "", AgentStuck: formVal(r, "atascados") != "",
			SwarmStall: formVal(r, "enjambre") != "", Limits: formVal(r, "topes") != "", AgentIdle: formVal(r, "parados") != "", QueueDrained: formVal(r, "cola_vacia") != "", ShowText: formVal(r, "texto") != "", QuietFrom: from, QuietTo: to}))
	}
	s.finish(w, r, phonePath, err, "Guardado.")
}

func (s *Server) phoneRemove(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	id, ok := s.phoneDeviceID(w, r)
	if !ok {
		return
	}
	s.finish(w, r, phonePath, phoneErr(s.push.Remove(r.Context(), u.ID, id)), "Dispositivo quitado. Ya no recibe avisos.")
}

func (s *Server) phoneTest(w http.ResponseWriter, r *http.Request, u store.User, limit *windowLimiter) {
	id, ok := s.phoneDeviceID(w, r)
	if !ok {
		return
	}
	var err error
	if allowed, _ := limit.allow(u.ID.String()); !allowed {
		err = errString("Ya pediste varios avisos de prueba. Espera un minuto.")
	} else {
		err = s.push.Test(r.Context(), u.ID, id)
		switch {
		case err == nil:
		case errors.Is(err, push.ErrNotFound):
			err = phoneErr(err)
		case errors.Is(err, push.ErrGone):
			err = errString("El servicio de avisos ya no conoce ese dispositivo y lo quitamos. Actívalo otra vez desde él.")
		default:
			slog.WarnContext(r.Context(), "push: no salió el aviso de prueba", "usuario", u.Handle, "error", err)
			err = errString("El servicio de avisos no aceptó el envío. Prueba más tarde.")
		}
	}
	s.finish(w, r, phonePath, err, "Aviso de prueba enviado. Llega en unos segundos.")
}
