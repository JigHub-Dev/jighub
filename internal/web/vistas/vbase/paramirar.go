package vbase

import (
	"context"
)

type CtxBadge struct{}

type CtxModBadge struct{}

func modBadgeOf(ctx context.Context) int {
	n, _ := ctx.Value(CtxModBadge{}).(int)
	return n
}

func badgeOf(ctx context.Context) int {
	n, _ := ctx.Value(CtxBadge{}).(int)
	return n
}
