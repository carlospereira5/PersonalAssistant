package llm

// ToolDef define una herramienta que el LLM puede invocar.
type ToolDef struct {
	Name        string
	Description string
	Parameters  []ParamDef
	Required    []string

	// ServerTool, si no está vacío, indica que este tool es un server tool
	// (ej: "openrouter:web_search"). En ese caso, Name, Description, Parameters
	// y Required se ignoran, y el tool se envía con el type especificado.
	// Server tools son ejecutados por el proveedor (OpenRouter) server-side,
	// no por nuestro código.
	ServerTool string
}

// ParamDef define un parámetro de una herramienta.
type ParamDef struct {
	Name        string
	Type        string // "string", "integer", "number", "boolean", "array"
	Description string
	Enum        []string
	Items       string // tipo de los elementos cuando Type=="array", e.g. "string"
}

// ToolCall representa una invocación de herramienta pedida por el LLM.
type ToolCall struct {
	// ID identifica la llamada. Es obligatorio para encadenar el resultado
	// en una completion stateless: el proveedor empareja por ID, no por nombre.
	ID   string
	Name string
	Args map[string]any
}

// ServerToolWebSearch es la búsqueda web del lado del proveedor (OpenRouter).
// Lo ejecuta el proveedor, así que su resultado nunca pasa por nuestro
// dispatcher. Vive acá para que el harness reactivo y las rutinas construyan
// exactamente el mismo ToolDef sin acoplarse al paquete agent.
const ServerToolWebSearch = "openrouter:web_search"
