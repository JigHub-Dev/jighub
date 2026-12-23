package vbase

import (
	"context"
)

type CtxNews struct{}

func newsOf(ctx context.Context) bool {
	unread, _ := ctx.Value(CtxNews{}).(bool)
	return unread
}
