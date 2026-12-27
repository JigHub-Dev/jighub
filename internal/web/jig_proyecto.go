package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Lo que pide `jig clone https://jighub/organización/proyecto` antes de copiar (docs/CUENTAS-Y-PERMISOS.md «Máquinas»): con qué
// servidor de jig hablar y cómo se llama allí el proyecto. No usa la sesión del navegador: entra sin nada en un proyecto público,
// o con el token de `jig login` y su prueba DPoP. Lo que no existe y lo que no se puede leer contestan exactamente lo mismo.

const jigDiscoveryPerMinute = 60

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		lim := newLimiter(jigDiscoveryPerMinute, time.Minute).named(obs.LimiterAPI)
		p.HandleFunc("GET /{org}/{proj}/.well-known/jig-project", func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r)
			if !lim.allow(ip) {
				s.jigProjectError(w, http.StatusTooManyRequests, "rate_limited", overRate(w, r, lim, ip, "consultas del proyecto desde tu dirección")) // idioma: no (lo recibe jig)
				return
			}
			// Con `jig login` verificado no se gasta el cupo de la dirección.
			s.jigProject(w, r.WithContext(tope.WatchIdentity(r.Context(), func(string, string) { lim.refund(ip) }, nil)))
		})
	})
}

// jigMachine es la sesión de `jig login` que hace la petición: la cuenta y los alcances de su token.
type jigMachine struct {
	actor  authz.Actor
	scopes []string
}

func (s *Server) jigProjectError(w http.ResponseWriter, status int, code, description string) {
	s.writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// jigMachineOf valida la cabecera `Authorization: DPoP` de `jig login`. Un token que no vale, de otra clase, de una cuenta
// apagada o de una máquina ya revocada es tokens.ErrInvalidToken.
func (s *Server) jigMachineOf(r *http.Request) (jigMachine, error) {
	ctx := r.Context()
	var none jigMachine
	scheme, access, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	proofs := r.Header.Values("DPoP")
	if !strings.EqualFold(scheme, "DPoP") || len(proofs) != 1 {
		return none, tokens.ErrInvalidToken
	}
	htu := strings.TrimRight(s.cfg.BaseURL, "/") + r.URL.EscapedPath()
	c, err := s.exch.MachineAccess(ctx, strings.TrimSpace(access), proofs[0], r.Method, htu)
	if err != nil {
		return none, err
	}
	id, err := uuid.Parse(c.UID)
	if err != nil || c.ClientID != oauthsrv.ClientJig || c.Cnf == nil {
		return none, tokens.ErrInvalidToken
	}
	u, err := s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DisabledAt.Valid {
		return none, tokens.ErrInvalidToken
	}
	if err != nil {
		return none, err
	}
	grant, err := s.q.MachineGrantID(ctx, store.MachineGrantIDParams{Jkt: c.Cnf.JKT, UserID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, tokens.ErrInvalidToken
	}
	if err != nil {
		return none, err
	}
	authz.Identify(ctx, u.ID)
	// Con su credencial, para que rija la autorización por SSO (authz/sso_tokens.go).
	actor := authz.ActorOf(u).WithToken(authz.TokenScope{ID: grant, Permissions: map[authz.Action]bool{authz.ProjectRead: true}})
	return jigMachine{actor: actor, scopes: strings.Fields(c.Scope)}, nil
}

// jigReadable busca el proyecto y dice si quien pide puede leerlo: cualquiera si es público; si no, una máquina cuyo token lo
// incluya y cuya cuenta todavía lo vea.
func (s *Server) jigReadable(ctx context.Context, orgSlug, slug string, m *jigMachine) (store.Project, bool, error) {
	var none store.Project
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return none, false, err
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return none, false, err
	}
	res := authz.ProjectRes(p)
	ok := p.JigdDoubtMs == nil && (s.authz.Can(ctx, authz.Anonymous(), authz.ProjectRead, res) ||
		m != nil && slices.Contains(m.scopes, scope.Project(p.JigdProject, scope.Read)) && s.authz.Can(ctx, m.actor, authz.ProjectRead, res))
	return p, ok, nil
}

func (s *Server) jigProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Add("Vary", "Authorization")
	broken := func(err error) {
		slog.ErrorContext(ctx, "jig-project", "ruta", r.URL.Path, "error", err)
		s.jigProjectError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "No se pudo comprobar el acceso; vuelve a intentarlo.") // idioma: no (lo recibe jig)
	}
	var machine *jigMachine
	if r.Header.Get("Authorization") != "" {
		m, err := s.jigMachineOf(r)
		if errors.Is(err, tokens.ErrInvalidToken) {
			s.audit.Log(ctx, audit.Event{Action: audit.TokenRejected, ResourceKind: "device", Result: audit.Denied, IP: clientIP(r),
				Detail: map[string]any{"ruta": r.URL.Path}})
			tope.Refused(ctx, tope.ByHeader)
			w.Header().Set("WWW-Authenticate", `DPoP error="invalid_token", algs="Ed25519"`)
			s.jigProjectError(w, http.StatusUnauthorized, "invalid_token", "El token no es válido, venció o la máquina se revocó: jig login.") // idioma: no (lo recibe jig)
			return
		}
		if err != nil {
			broken(err)
			return
		}
		machine = &m
		tope.Proven(ctx, tope.ByHeader, m.actor.ID.String())
	}
	p, ok, err := s.jigReadable(ctx, r.PathValue("org"), r.PathValue("proj"), machine)
	switch {
	case err != nil:
		broken(err)
	case !ok:
		s.jigProjectError(w, http.StatusNotFound, "not_found", "No existe o no tienes acceso.") // idioma: no (lo recibe jig)
	case s.cfg.JigdRemoteURL() == "":
		s.jigProjectError(w, http.StatusServiceUnavailable, "remote_unavailable", onboarding.NoJigAddressAny)
	default:
		s.writeJSON(w, http.StatusOK, map[string]string{"server": s.cfg.JigdRemoteURL(), "project": p.JigdProject})
	}
}
