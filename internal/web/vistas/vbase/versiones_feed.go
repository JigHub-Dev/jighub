package vbase

import (
	"jighub/internal/web/ui"
)

// withFeed añade a la cabecera de la página el enlace al feed Atom, para que los lectores de feeds lo encuentren.
func WithFeed(sp ui.ShellProps, href, title string) ui.ShellProps {
	sp.FeedHref, sp.FeedTitle = href, title
	return sp
}
