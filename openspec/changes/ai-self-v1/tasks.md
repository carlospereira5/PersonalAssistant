# Tasks: AI Self v1

## Review Workload Forecast

Estimado: 2.300–2.900 líneas. Entrega: 5 commits secuenciales sobre `main`, un commit por unidad. Cada commit compila y testea; el corte existe para rollback, no para revisión externa.

```text
Decision needed before apply: No
Chained PRs recommended: Yes
Chain strategy: stacked-to-main
400-line budget risk: High
```

### Work Units

| Unit | Goal | Test | Harness | Rollback |
|---|---|---|---|---|
| 1 | Dominio, esquema, repos, archivos | `go test ./internal/...` | N/A | `internal/`, `data/` |
| 2 | Completion + assembler | `go test ./agent/...` | N/A | `agent/llm/complete*.go`, `agent/assembly/` |
| 3 | Reactivo + tareas | `go test ./agent/...` | WhatsApp: texto y audio reales | `agent/harness.go`, `agent/tools.go` |
| 4 | Ticks | `go test ./internal/services/...` | tick manual con clock fijo | `internal/services/` |
| 5 | Cableado y docs | `go vet ./...` | arranque + QR + primer mensaje | `main.go`, `SOUL.md`, docs |

## Phase 1: Fundación

- [x] 1.1 Tipos, interfaces y `ErrNotFound` en `internal/domain/`.
- [x] 1.2 `internal/db/store.go`: WAL, `busy_timeout`, una conexión.
- [x] 1.3 `migrate.go`: seis tablas `STRICT` + `PRAGMA user_version = 1`.
- [x] 1.4 Repos: `message`, `task`, `initiative`, `diary`, `tick`, `profile`.
- [x] 1.5 Fronteras de día local por `time.Location`, no por string.
- [x] 1.6 `internal/files/profile.go`: carga, escritura atómica, SHA-256.
- [x] 1.7 Tests de repos con archivo temporal y `FixedZone`.
- [x] 1.8 Tests de `USER.md`: atomicidad y hash.

## Phase 2: Completion y Assembler

- [x] 2.1 `CompletionRequest/Response` y `Completion` en `agent/llm/complete.go`.
- [x] 2.2 Impl OpenAI-compatible reusando el cliente existente.
- [x] 2.3 `agent/assembly`: orden fijo de siete secciones.
- [x] 2.4 Fuentes: `SOUL.md`, `USER.md`, diario 7d, tareas, hoy, iniciativas, modo.
- [x] 2.5 Tags `trusted`/`untrusted`; identidad no derivable de entrada.
- [x] 2.6 Tests: orden, presupuesto, marcado de confianza.

## Phase 3: Reactivo y tareas

- [x] 3.1 `agent/harness.go`: `Chat` sin sesión, con assembler + completion.
- [x] 3.2 `agent/tools.go`: registro, dispatch y tope de iteraciones.
- [x] 3.3 Persistir mensaje del usuario antes de inferir; respuesta después de enviar.
- [x] 3.4 Tools `create_task`, `list_tasks(range)`, `update_task_status`.
- [x] 3.5 `deadline` opcional punta a punta; rango y vencidas en TZ local.
- [x] 3.6 Tests: reactivo con dobles; rango, vencidas, "mañana" a las 22:00.
- [x] 3.7 Verificar que el reactivo no consume cupo proactivo.

## Phase 4: Ticks

- [x] 4.1 `tick_runs`: claim, takeover de `failed`, catch-up al arrancar.
- [x] 4.2 `proactive`: ventana 08:00–23:00, cupo 5, assembler en modo `proactive`.
- [x] 4.3 `initiatives`: `pending → answered|expired` a 24 h; nunca repetir tema.
- [x] 4.4 `journal`: cierre 23:59 idempotente, regenerable desde `messages`.
- [x] 4.5 Reconciliación semanal: diff de `USER.md`, versión, rollback.
- [x] 4.6 Tests: cupo, expiración, doble ejecución, catch-up, regeneración.

## Phase 5: Cableado y docs

- [x] 5.1 `main.go`: DB, LLM, harness, `whatsapp.Config{Handler, Transcribe}`.
- [x] 5.2 `Outbound`: `SendText` sobre `LastChat` con fallback a `AdminJID`.
- [x] 5.3 Ticker de fondo + catch-up de los tres ticks al arrancar.
- [x] 5.4 `SOUL.md` sembrado; `USER.md` vacío y editable.
- [x] 5.5 Reescribir `AGENTS.md` y `ROADMAP.md` para el harness.
