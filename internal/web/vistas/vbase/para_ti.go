package vbase

import (
	"jighub/internal/community"
)

// ForYouItemVM es un proyecto sugerido.
type ForYouItemVM struct {
	Card    community.GalleryCard
	Reasons []string
}

// ForYouVM es el dato de la página.
type ForYouVM struct {
	Page
	Items []ForYouItemVM
}
