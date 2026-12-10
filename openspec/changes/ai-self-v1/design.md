# Design: AI Self v1

## Technical Approach

Base verde. Sobreviven dos piezas: `agent/llm` (proveedor, sin dependencias internas) y `whatsapp` (transporte puro). El resto se escribe una vez contra las siete specs. Sin migraciones incrementales ni flag: el esquema nace completo.

## Architecture Decisions

| # | Decisión | Alternativas | Rationale |
|---|---|---|---|
| D1 | `Completion` stateless (system + messages + tools) junto a `Session` | Reusar `Session` con prompt por turno | `Session` congela el system prompt al crearse; el ensamblado por activación exige enviarlo en cada llamada |
| D2 | Orden fijo de 7 secciones, instrucción de modo al final | Prompt narrativo libre | Prefijo estable → prompt caching; la instrucción volátil no invalida el prefijo |
| D3 | Tres caminos de escritura: `messages`, `tasks`, `initiatives` | Escribir facts por turno; eventos por mensaje | Evita escrituras dobles; diario y perfil quedan reconstruibles |
| D4 | `tick_runs(kind, window_start)` PK + catch-up al arrancar | `time.Ticker` en memoria | Idempotencia durable por ventana; el proceso puede estar caído |
| D5 | `data/USER.md` como fuente de verdad + `user_profile_versions` + escritura atómica temp/rename | Fila en DB; git como historial | Diff y rollback sin meter git en el servicio |
| D6 | Una sola conexión SQLite; materializar filas antes de inferir | Pool concurrente | Con una conexión, sostener un `Rows` durante la llamada al LLM bloquea todo el proceso |
| D7 | Cupo proactivo = `COUNT` sobre `initiatives` del día local, antes de invocar | Contador en memoria | Durable, idempotente, sin estado paralelo |
| D8 | El canal es transporte: `Handler` entrante + `Outbound` saliente + `Transcribe` inyectado | `Bot`/`Messenger`/`Message` como en el proyecto viejo | La flecha de dependencia se invierte: `whatsapp` no importa al harness y el harness no importa `whatsapp`. El cableado vive en `main` |
| D9 | Esquema escrito de una vez; `PRAGMA user_version` desde el día 1 | Migraciones aditivas + rebuild + flag | No hay datos que preservar. `tasks.deadline` nace NULL-able y no se reconstruye nada |
| D10 | Notas de voz: reusar `llm.Transcribe` e inyectarlo en el canal | Transcribir dentro del harness; descartar audio | `llm.LLM` ya expone `Transcribe`; el canal mueve bytes y entrega texto, sin saber de proveedores |

## Data Flow

```
Wiring:   main: llm.New → db.Open → harness.New(assembler, tools, outbound)
          whatsapp.New(Config{Handler: harness.Chat, Transcribe: llm.Transcribe})

Reactive: Inbound → Record(user) → Assembler → Completion → Tools → Outbound → Record(agent)
Hourly:   Claim → quota → Assembler(proactive) → Completion → Outbound → initiative
Daily:    Claim → messages[day] → Completion(journal) → diary_entries upsert
Weekly:   Claim → tasks + diary[7d] → USER.md diff → version → atomic write
```

## File Changes

| File | Action | Description |
|---|---|---|
| `agent/llm/{complete,openai_complete}.go` | Create | Contrato stateless + impl sobre el cliente existente |
| `agent/assembly/{assembler,sections}.go` | Create | Orden, presupuesto, tags de confianza |
| `agent/harness.go`, `agent/tools.go` | Create | Loop reactivo y dispatch de tools |
| `internal/domain/*.go`, `internal/db/*.go` | Create | Entidades, esquema, repos |
| `internal/files/profile.go` | Create | `USER.md` atómico + hash + versiones |
| `internal/services/{proactive,journal}/` | Create | Tres ticks |
| `cmd/assistant/main.go` | Create | Cableado completo |
| `whatsapp/{client,inbound,send}.go` | Rewrite | Transporte puro (hecho) |
| `SOUL.md`, `data/USER.md`, `AGENTS.md`, `ROADMAP.md` | Create/Rewrite | Identidad, perfil y docs del harness |

## Interfaces / Contracts

```go
// Canal (whatsapp) — implementado por el transporte.
type Handler func(ctx context.Context, in Inbound) (string, error)

// Harness — lo que el canal invoca.
type Outbound func(ctx context.Context, text string) error

type CompletionRequest struct {
    System      string
    Messages    []Message
    Tools       []ToolDef
    Temperature float32
}
type Completion interface {
    Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

type Trust string // "trusted" | "untrusted"
type Mode  string // "reactive" | "proactive" | "journal" | "weekly"

type Assembler interface {
    Build(ctx context.Context, mode Mode, now time.Time) (string, error)
}
```

Tablas (todas `STRICT`, timestamps RFC3339 UTC): `messages(id, ts, role, content, mode)`, `tasks(id, name, deadline NULL, status, description)`, `initiatives(id, sent_at, topic, message, status, answered_at)`, `diary_entries(day PK, summary, highlights, source_ids, created_at)`, `tick_runs(kind, window_start, status, started_at, finished_at, error, PK(kind,window_start))`, `user_profile_versions(id, content_hash, content, created_at)`.

## Testing Strategy

| Layer | What | Approach |
|---|---|---|
| Unit | Orden y presupuesto del assembler | Secciones falsas, sin DB |
| Unit | Cupo, expiración, ticks idempotentes | SQLite en memoria + `FixedZone` |
| Unit | Fronteras de día local y `USER.md` atómico | 23:59/00:01 en TZ de prueba; `t.TempDir()` |
| Integration | Reactivo y audio | Doble de `Completion`, `Outbound` que captura, `Transcribe` falso |

## Threat Matrix

N/A — sin routing, shell ni automatización VCS. El texto de una nota de voz entra como `untrusted` y nunca puede escribir `SOUL.md` ni `USER.md`.

## Bootstrap / Rollout

1. `data/assistant.db` nace vacía (`user_version = 1`); `SOUL.md` y `USER.md` se siembran si faltan.
2. Primer uso: pairing por QR, un mensaje, el diario arranca en el primer cierre.
3. Rollback = borrar `data/` y el store de whatsmeow.

## Open Questions

- [ ] Modelo y temperatura por modo; ¿el tick usa uno más barato?
- [ ] Timezone: una sola fuente de configuración para todo el harness.
- [x] Cierre diario 23:59 con regeneración desde `messages`.
- [x] Audio en v1 vía `llm.Transcribe`.
