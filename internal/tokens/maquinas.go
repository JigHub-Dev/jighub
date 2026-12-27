package tokens

import (
	"github.com/google/uuid"

	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// Lo que el flujo de dispositivo (internal/oauthsrv) usa del emisor: la misma prueba DPoP, las mismas reclamaciones de cuenta, el
// mismo cálculo de alcance y la misma clave de firma que el intercambio de tokens. No hay un segundo emisor.

// DeviceAuthorizationURL es la dirección donde una máquina pide entrar; la que debe llevar `htu` su prueba DPoP.
func (e *Exchanger) DeviceAuthorizationURL() string { return e.Issuer + "/oauth/device_authorization" }

// ProofKey valida una prueba DPoP de un POST a htu y devuelve la huella y la clave pública de quien la firmó.
func (e *Exchanger) ProofKey(ctx context.Context, proof, htu string) (string, JWK, error) {
	return e.dpop.VerifyKey(ctx, proof, http.MethodPost, htu)
}

// Audience resuelve el jigd para el que se pide un token: el pedido, si jighub emite para él, o el único configurado.
func (e *Exchanger) Audience(requested string) (string, bool) {
	if requested == "" && len(e.Audiences) == 1 {
		return e.Audiences[0], true
	}
	return requested, requested != "" && slices.Contains(e.Audiences, requested)
}

// ProjectScopes es lo que el actor puede hacer ahora mismo en cada proyecto de jig, con el formato de jigd. Sin alcances
// `all:`: una máquina nunca los lleva. Un proyecto ajeno solo entra si no es público y la sesión lo eligió por su nombre.
func (e *Exchanger) ProjectScopes(ctx context.Context, actor authz.Actor) ([]string, error) {
	return e.scopesFor(ctx, actor, false, false, nil, nil)
}

// ProjectCap es el tope de quien aprueba la sesión de un agente: todo lo que puede, también en lo ajeno. No se
// emite tal cual, se cruza con lo del agente.
func (e *Exchanger) ProjectCap(ctx context.Context, actor authz.Actor) ([]string, error) {
	return e.scopesFor(ctx, actor, false, true, func(string) bool { return true }, nil)
}

// AccountToken firma un token de acceso de 5 minutos a nombre de una cuenta (persona o agente), ligado a la clave `jkt`.
// approver es la persona que aprobó la sesión de máquina.
func (e *Exchanger) AccountToken(ctx context.Context, owner store.User, approver uuid.UUID, clientID, audience, jkt string, scopes []string) (string, Claims, error) {
	c := e.accountClaims(ctx, owner)
	return e.machineToken(ctx, c, approver, clientID, audience, jkt, scopes)
}

// MachineAccess valida el token de acceso que `jig login` presenta a jighub (`Authorization: DPoP`) con la prueba de esta petición:
// prueba nueva y para este método y dirección (`htu`), atada a ese token (`ath`), y token firmado aquí, vigente y ligado a la
// clave de la prueba (`cnf.jkt`). Que sirva o no para algo lo decide quien llama. Cualquier fallo del token o de la prueba es
// ErrInvalidToken; otro error es del almacén.
func (e *Exchanger) MachineAccess(ctx context.Context, access, proof, method, htu string) (Claims, error) {
	var none Claims
	jkt, err := e.dpop.Verify(ctx, proof, method, htu)
	if errors.Is(err, ErrDPoP) {
		return none, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if err != nil {
		return none, err
	}
	p, err := parseJWS(proof)
	if err != nil {
		return none, ErrInvalidToken
	}
	var sent dpopClaims
	sum := sha256.Sum256([]byte(access))
	if json.Unmarshal(p.payload, &sent) != nil || sent.Ath != b64.EncodeToString(sum[:]) {
		return none, fmt.Errorf("%w: la prueba no es de este token (ath)", ErrInvalidToken) // idioma: no: lo leen la API o los registros
	}
	keys := e.keys.JWKS(ctx)
	for _, aud := range e.Audiences {
		if c, err := Verify(access, keys, VerifyOptions{Issuer: e.Issuer, Audience: aud, Now: e.now(), JKT: jkt}); err == nil {
			return c, nil
		}
	}
	return none, ErrInvalidToken
}

// RunnerSubject es el `sub` de un runner, y el nombre con el que jigd lo conoce (`runner_list`, `runner_revoke`).
func RunnerSubject(id uuid.UUID) string { return "runner:" + id.String() }

// RunnerToken firma el token de un runner (P16 §6.1): `sub` es `runner:<id>`, `responsible` su organización
// (OrgResponsible: con ella jig le da los trabajos de sus proyectos) y `human` su dueña (`human_id`, su id), que es con lo que jig dice quién lo registró y distingue las máquinas de dos personas. No decide como ella: su alcance
// solo es `run`.
func (e *Exchanger) RunnerToken(ctx context.Context, runner store.Runner, clientID, audience string, scopes []string) (string, Claims, error) {
	sub := RunnerSubject(runner.ID)
	all := rls.Maintenance(ctx, "firmar hacia jigd: de quién es el runner") // idioma: no: motivo para los registros
	owner, err := e.q.GetUser(all, runner.OwnerUserID)
	if err != nil {
		return "", Claims{}, err
	}
	responsible, err := OrgResponsible(all, e.q, runner.OrgID)
	if err != nil {
		return "", Claims{}, err
	}
	c := Claims{Iss: e.Issuer, Sub: sub, Handle: sub, Kind: "runner", Responsible: responsible,
		RunnerName: runner.Name, Human: owner.Handle, HumanID: owner.ID.String()}
	return e.machineToken(ctx, c, uuid.Nil, clientID, audience, runner.Jkt, scopes)
}

// probeProject es el proyecto del alcance del token de la pregunta: no hay ninguno que se llame así, y no abre nada.
const probeProject = "jighub-sin-proyecto"

// IdleRunnerScopes es el alcance del token de un runner sin ningún proyecto: con él jigd le deja preguntar y no le da
// trabajo. El nombre es al azar para que nadie pueda crear antes un proyecto que se llame así.
func IdleRunnerScopes() []string {
	return []string{scope.Project(probeProject+"-"+uuid.NewString(), scope.Run)}
}

// probeTTL es lo que vive ese token: se usa en el acto.
const probeTTL = 30 * time.Second

// ProbeRunnerToken firma el token con el que jighub pregunta a jigd si un runner sigue admitido (jigd.Client.RunnerDenied),
// ligado a la clave jkt de quien pregunta. No es para la máquina: no se le entrega, no queda anotado y su alcance no abre
// ningún proyecto. Con el runner ya revocado en jighub, o sin quien responda por él, no se firma.
func (e *Exchanger) ProbeRunnerToken(ctx context.Context, runner store.Runner, jkt string) (string, error) {
	if len(e.Audiences) == 0 {
		return "", errors.New("no hay ningún jigd para el que firmar") // idioma: no: lo leen la API o los registros
	}
	ctx = authz.AsSystem(rls.Maintenance(ctx, "preguntar a jigd por un runner")) // idioma: no: motivo para los registros
	owner, err := e.q.GetUser(ctx, runner.OwnerUserID)
	if err != nil {
		return "", err
	}
	responsible, err := OrgResponsible(ctx, e.q, runner.OrgID)
	if err != nil {
		return "", err
	}
	sub, now := RunnerSubject(runner.ID), e.now()
	c := Claims{Iss: e.Issuer, Sub: sub, Handle: sub, Kind: "runner", Responsible: responsible, RunnerName: runner.Name,
		Human: owner.Handle, HumanID: owner.ID.String(), Aud: e.Audiences[0], ClientID: "jig-runner",
		Scope: scope.Project(probeProject, scope.Run), Iat: now.Unix(), Nbf: now.Unix(), Exp: now.Add(probeTTL).Unix(), Cnf: &Cnf{JKT: jkt}}
	tok, _, err := e.keys.Mint(ctx, c, uuid.Nil, now)
	return tok, err
}

func (e *Exchanger) machineToken(ctx context.Context, c Claims, backer uuid.UUID, clientID, audience, jkt string, scopes []string) (string, Claims, error) {
	now := e.now()
	if a, ok := ctx.Value(antesKey{}).(antes); ok {
		now = a.hora // el `iat` de antes de mirar nada: un corte de cuenta hecho mientras tanto también lo alcanza
	}
	if from, ok := ctx.Value(sinceKey{}).(time.Time); ok && now.Before(from) {
		now = from // nunca antes de la hora del corte de la sesión reemplazada (desde.go)
	}
	c.Aud, c.ClientID, c.Scope, c.Nbf, c.Cnf = audience, clientID, strings.Join(scopes, " "), now.Unix(), &Cnf{JKT: jkt}
	c.Iat, c.Exp = now.Unix(), now.Add(AccessTTL).Unix()
	return e.mint(ctx, c, backer, time.Unix(c.Iat, 0))
}
