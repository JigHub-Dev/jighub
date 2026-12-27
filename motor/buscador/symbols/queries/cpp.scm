(class_specifier name: (type_identifier) @name) @definition.class
(alias_declaration name: (type_identifier) @name) @definition.type
(namespace_definition name: (namespace_identifier) @name) @definition.module
(function_declarator declarator: (qualified_identifier) @name) @definition.function
(function_declarator declarator: (destructor_name) @name) @definition.function
(function_declarator declarator: (operator_name) @name) @definition.function
