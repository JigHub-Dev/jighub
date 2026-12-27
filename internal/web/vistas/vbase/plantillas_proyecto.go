package vbase

// TemplateChoice es una plantilla que se puede elegir. Value es «organización/proyecto».
type TemplateChoice struct {
	Value, Description, Visibility string
	Checked                        bool
}

// FromTemplateVM es el formulario «Nuevo proyecto desde una plantilla».
type FromTemplateVM struct {
	Page
	Orgs      []OrgChoice
	Templates []TemplateChoice
	Val       map[string]string
	Vis       []VisOpt
	Error     string
	Notice    string // el dueño elegido no es el que pedía la dirección
	// CanCreateOrg: la cuenta puede crear organizaciones aquí.
	CanCreateOrg bool
}
