package jigd

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"lukechampine.com/blake3"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md). `git_bundle` entrega la historia git del tronco por trozos, también por la red y
// con `host_only`. Es de lectura. jig se niega (`Forbidden`, `details.reason` private_paths o private_content) si esa historia no
// puede salir. Lo que contesta no se da por bueno: se acota y se comprueba entero.

const (
	bundleChunk   = 4 << 20          // lo más que trae un trozo
	maxBundleLine = 8 << 20          // una respuesta: el trozo en base64 y lo que lo envuelve
	bundleTimeout = 15 * time.Minute // el primer trozo espera a que jig exporte la historia y arme el archivo
	bundleRef     = "refs/heads/main"
)

var (
	// ErrBundleTooLarge dice que la historia pasa del tope que se pidió a GitBundle.
	ErrBundleTooLarge = errors.New("la historia git pasa del tope") // idioma: no (registro)
	// ErrBundle es una respuesta de `git_bundle` que no cuadra (tamaños, hash, trozos).
	ErrBundle = errors.New("jigd entregó un bundle que no cuadra") // idioma: no (registro)

	errBundleChanged = fmt.Errorf("%w: la descarga cambió a la mitad", ErrBundle) // idioma: no (registro)

	gitSHA     = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	bundleHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func init() { readOnlyOps["git_bundle"] = true }

// maxResponse es lo más que se lee de una respuesta a op.
func maxResponse(op string) int {
	if op == "git_bundle" {
		return maxBundleLine
	}
	return maxLine
}

// GitBundle es un `git bundle` ya descargado.
type GitBundle struct {
	Tip, Base  uint64
	Head       string // confirmación de @Tip; vacía si no hay nada después de Base
	BaseCommit string // la de @Base; vacía sin base
	Size       int64  // 0: no hay nada después de Base y no se escribió historia
}

type bundlePiece struct {
	Tip        uint64  `json:"tip"`
	Base       uint64  `json:"base"`
	Ref        string  `json:"ref"`
	HeadCommit *string `json:"head_commit"`
	BaseCommit *string `json:"base_commit"`
	Size       int64   `json:"size"`
	Hash       *string `json:"hash"`
	Offset     int64   `json:"offset"`
	EOF        bool    `json:"eof"`
	Content    string  `json:"content_base64"`
}

// AcceptsGitBundle dice si ese jigd sabe entregar la historia git. `ping` no lo anuncia: se pide sin proyecto, y uno que la conoce
// contesta que falta, mientras que uno anterior contesta que no conoce la operación. El sí se recuerda.
func (c *Client) AcceptsGitBundle(ctx context.Context) (bool, error) {
	if c.bundles.Load() {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Con `call` y no `Call`: que conteste que falta el proyecto es lo esperado y no cuenta como fallo de jigd en las métricas.
	err := c.call(WithTrunk(ctx, ""), "git_bundle", nil, nil)
	var e *Error
	switch {
	case errors.As(err, &e) && e.Code == CodeOutdated:
		return false, nil
	case err == nil || errors.As(err, &e) && e.Code == "InvalidArgument" && !e.NotJig:
		c.bundles.Store(true)
		return true, nil
	}
	return false, err
}

// GitBundle escribe en path la historia de project posterior a @base (0: entera) hasta la punta, con max bytes como mucho. Si falla,
// no deja el archivo.
func (c *Client) GitBundle(ctx context.Context, project string, base uint64, path string, max int64) (GitBundle, error) {
	out, err := c.gitBundle(ctx, project, base, path, max)
	if errors.Is(err, errBundleChanged) { // jig tiró esa descarga o la rehízo: una vez más desde el principio
		out, err = c.gitBundle(ctx, project, base, path, max)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return out, err
}

func (c *Client) gitBundle(ctx context.Context, project string, base uint64, path string, max int64) (out GitBundle, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return out, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	bad := func(why string) (GitBundle, error) { return GitBundle{}, fmt.Errorf("%w: %s", ErrBundle, why) }
	h := blake3.New(32, nil)
	var hash string
	var offset int64
	for {
		args := map[string]any{"project": project, "length": bundleChunk}
		if base > 0 {
			args["base"] = base
		}
		if offset > 0 {
			args["tip"], args["offset"] = out.Tip, offset
		}
		var p bundlePiece
		if err := c.Call(ctx, "git_bundle", args, &p); err != nil {
			var e *Error
			if offset > 0 && errors.As(err, &e) && e.Code == "Conflict" {
				return out, errBundleChanged
			}
			return out, err
		}
		if offset == 0 {
			if p.Base != base || p.Tip < base {
				return bad("no es el tramo pedido") // idioma: no (registro)
			}
			out.Tip, out.Base = p.Tip, base
			if p.Size == 0 {
				if p.Tip != base {
					return bad("vacío sin estar al día") // idioma: no (registro)
				}
				return out, nil
			}
			if p.Size > max {
				return GitBundle{}, ErrBundleTooLarge
			}
			if p.Size < 0 || p.Ref != bundleRef || p.HeadCommit == nil || !gitSHA.MatchString(*p.HeadCommit) || p.Hash == nil || !bundleHash.MatchString(*p.Hash) {
				return bad("faltan datos o no tienen la forma esperada") // idioma: no (registro)
			}
			if base > 0 {
				if p.BaseCommit == nil || !gitSHA.MatchString(*p.BaseCommit) {
					return bad("sin la confirmación de partida") // idioma: no (registro)
				}
				out.BaseCommit = *p.BaseCommit
			}
			out.Size, out.Head, hash = p.Size, *p.HeadCommit, *p.Hash
		} else if p.Tip != out.Tip || p.Size != out.Size || p.Hash == nil || *p.Hash != hash {
			return out, errBundleChanged
		}
		data, err := base64.StdEncoding.DecodeString(p.Content)
		n := int64(len(data))
		if err != nil || p.Offset != offset || n == 0 || n > bundleChunk || n > out.Size-offset {
			return bad("un trozo que no toca") // idioma: no (registro)
		}
		if _, err := f.Write(data); err != nil {
			return out, err
		}
		_, _ = h.Write(data)
		offset += n
		if offset == out.Size {
			break
		}
		if p.EOF {
			return bad("acaba antes de tiempo") // idioma: no (registro)
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		return bad("el contenido no es el anunciado") // idioma: no (registro)
	}
	return out, nil
}
