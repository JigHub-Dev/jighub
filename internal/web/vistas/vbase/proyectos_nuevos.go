package vbase

// OrgChoice es un dueño posible de un proyecto nuevo: el espacio propio o una organización.
type OrgChoice struct {
	Slug, Name string
	Selected   bool
}
