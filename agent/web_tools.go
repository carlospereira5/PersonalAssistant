package agent

import "github.com/carlospereira5/PersonalAssistant/agent/llm"

// WebSearchName es el tipo de server tool de OpenRouter. No tiene nombre ni
// Run: lo ejecuta el proveedor y su resultado no pasa por nuestro dispatcher.
//
// El contenido que devuelve es externo y no confiable. No puede tocar la
// identidad ni el perfil: esos solo se escriben por archivos y por la
// reconciliación semanal.
const WebSearchName = "openrouter:web_search"

// NewWebSearch builds the provider-side search capability. Se registra solo en
// el harness reactivo; los ticks no lo reciben, y así no hay gasto sorpresivo.
func NewWebSearch() Tool {
	return Tool{Definition: llm.ToolDef{ServerTool: WebSearchName}}
}
