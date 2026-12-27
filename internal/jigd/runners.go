package jigd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"jighub/internal/obs"
)

// runner_revoke (P16 de jig, §2.2): jighub avisa de que un runner queda revocado para que jigd deje de aceptarle resultados antes de
// que caduque su token. Por el socket local llega sin más. Por red pide `all:runners`, que solo sirve para eso (alcances.go).
func init() {
	writeOps["runner_revoke"] = true
	readOnlyOps["runner_revoked"] = true
}

// CapRunnerRevoked es la capacidad de `ping` que dice que existe `runner_revoked`, solo por el socket local (jig @522).
const CapRunnerRevoked = "runner_revoked"

// RunnerRevoked es la respuesta de `runner_revoke`.
type RunnerRevoked struct {
	Revoked  bool `json:"revoked"`
	Requeued int  `json:"requeued"` // trabajos que tenía y vuelven a la cola
}

// RevokeRunner revoca un runner en jigd. `id` es su `sub` entero (`runner:<id>`). A uno que nunca pidió trabajo jigd no lo
// conoce y contesta NotFound: no queda anotado, y su token caduca solo.
func (c *Client) RevokeRunner(ctx context.Context, id, reason string) (RunnerRevoked, error) {
	var out RunnerRevoked
	err := c.Call(ctx, "runner_revoke", map[string]any{"id": id, "reason": reason}, &out)
	return out, err
}

// ErrCannotAsk: este jigd no anuncia `runner_revoked` y por el socket local no hay otra forma de preguntarle por un runner.
var ErrCannotAsk = errors.New("este jigd no admite preguntar por un runner por el socket local") // idioma: no (error del protocolo con jigd)

const (
	// askRunnerTimeout es lo que se espera la respuesta: quien pregunta tiene a una máquina o a una persona esperando.
	askRunnerTimeout = 5 * time.Second
	// noJob es el trabajo del latido de la pregunta: no existe.
	noJob = "jighub-sin-trabajo"
	// reasonRunnerRevoked es el `details.reason` con el que jig niega todo a un runner revocado.
	reasonRunnerRevoked = "runner_revoked"
)

// RunnerDenied dice si jigd tiene revocado al runner `id` (el `sub` de sus tokens) del emisor `issuer` ("": de cualquiera).
// Por el socket local se pregunta con `runner_revoked`. Por red jigd no la admite, pero niega con `runner_revoked` cualquier
// petición de un runner revocado: se le manda, con un token de ese runner que firma sign para la clave jkt, el latido de un
// trabajo que no existe, que no cambia nada. Con error (jigd no contesta, o contesta otra cosa) no se sabe, y quien pregunta
// no da nada por bueno.
func (c *Client) RunnerDenied(ctx context.Context, id, issuer string, sign func(ctx context.Context, jkt string) (string, error)) (bool, error) {
	if c == nil {
		return false, ErrCannotAsk
	}
	if c.net == nil {
		return c.runnerRevoked(ctx, id, issuer)
	}
	tok, err := sign(ctx, c.net.jkt)
	if err != nil {
		return false, fmt.Errorf("jigd por red: no se pudo emitir el token del runner: %w", err) // idioma: no (error del protocolo con jigd)
	}
	ctx, cancel := context.WithTimeout(ctx, askRunnerTimeout)
	defer cancel()
	err = c.net.withToken(ctx, "runner_heartbeat", tok, map[string]any{"job_id": noJob, "lease": noJob}, c.requestID(ctx))
	var e *Error
	var d struct {
		Reason string `json:"reason"`
	}
	if errors.As(err, &e) && !e.NotJig && json.Unmarshal(e.Details, &d) == nil && d.Reason == reasonRunnerRevoked {
		return true, nil
	}
	return false, err
}

// runnerRevoked es RunnerDenied por el socket local. Cualquier fallo, también el de saber si jigd tiene la operación, cuenta
// como que no contesta (ErrUnavailable): lo que ya corre no se da por fallido por eso.
func (c *Client) runnerRevoked(ctx context.Context, id, issuer string) (bool, error) {
	ctx, cancel := context.WithTimeout(WithTrunk(ctx, ""), askRunnerTimeout)
	defer cancel()
	caps, err := c.capabilities(ctx)
	if err == nil && !slices.Contains(caps, CapRunnerRevoked) {
		return false, ErrCannotAsk
	}
	var out struct {
		Revoked bool `json:"revoked"`
	}
	if err == nil {
		args := map[string]any{"id": id}
		if issuer != "" {
			args["issuer"] = issuer
		}
		err = c.Call(ctx, "runner_revoked", args, &out)
	}
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return out.Revoked, nil
}

// withToken manda una operación con un token ya emitido para la clave de este transporte, sin guardar nada ni reintentar.
func (t *netTransport) withToken(ctx context.Context, op, tok string, args map[string]any, id string) error {
	body, err := json.Marshal(request{ID: id, Op: op, Args: args})
	if err != nil {
		return err
	}
	pr, err := t.proof(http.MethodPost, t.public+"/v1/"+op, tok)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/v1/"+op, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", jigLang)
	req.Header.Set("Authorization", "DPoP "+tok)
	req.Header.Set("DPoP", pr)
	if rid := obs.RequestID(ctx); rid != "" {
		req.Header.Set(obs.RequestIDHeader, rid)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return sinRespuesta(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return sinRespuesta(err)
	}
	// Un proxy puede devolver en su página de error las cabeceras que recibió: el token no pasa a ningún error.
	raw = bytes.ReplaceAll(raw, []byte(tok), []byte("[token]"))
	return markLimited(decodeResponse(op, resp.StatusCode, raw, nil), resp)
}
