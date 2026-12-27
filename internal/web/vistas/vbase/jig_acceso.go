package vbase

import (
	"context"

	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Qué puede hacer con jig quien lee esta instalación, para no enseñar órdenes que no le van a funcionar.
//
// En la instalación propia quien lee la web trabaja en la máquina de jigd y valen las órdenes de siempre. En la nube no: desde su equipo
// usa jig contra jigd con la dirección configurada para la red, con `jig login` y `jig clone` por delante.
type JigAccess struct {
	NoFolders bool   `json:"-"` // nube: quien lee no trabaja en la máquina de jigd
	Remote    string `json:"-"` // dirección de jigd para `jig login`; vacía si no está configurada
	Site      string `json:"-"` // dirección de jighub, que sirve el instalador de jig
	Upload    bool   `json:"-"` // jig está abierto por red: se puede traer código con `jig push` o, desde Git, con `jig git upload`
}

// unreachable: sin esa dirección no hay forma de conectar jig, ni por tanto una máquina de pruebas.
func (a JigAccess) Unreachable() bool { return a.NoFolders && a.Remote == "" }

// NoJigAddress es lo que se le dice a u donde irían las órdenes de jig y la instalación no tiene su dirección.
func NoJigAddress(ctx context.Context, u *store.User) string {
	return onboarding.NoJigAddressIn(ctx, u != nil && u.IsInstanceAdmin)
}

type KeyJigAccess struct{}

func jigAccessOf(ctx context.Context) JigAccess {
	a, _ := ctx.Value(KeyJigAccess{}).(JigAccess)
	return a
}

// jigFolders dice si se enseñan las órdenes de jig de quien trabaja en la máquina de jigd.
func JigFolders(ctx context.Context) bool { return !jigAccessOf(ctx).NoFolders }

// jigRemote es la dirección de jigd a la que se entra desde otra máquina; vacía si no hay.
func jigRemote(ctx context.Context) string { return jigAccessOf(ctx).Remote }

func jigSite(ctx context.Context) string { return jigAccessOf(ctx).Site }

// canBringGit dice si desde aquí se puede traer un repositorio de git (subiéndolo).
func CanBringGit(ctx context.Context) bool { return jigAccessOf(ctx).Upload }

// jigUnreachable dice que desde fuera todavía no hay forma de conectar jig.
func JigUnreachable(ctx context.Context) bool { return jigAccessOf(ctx).Unreachable() }
