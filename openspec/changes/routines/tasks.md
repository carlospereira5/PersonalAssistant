# Tasks: Routines

## Review Workload Forecast

Estimado: 1.100–1.500 líneas. Entrega: 5 commits secuenciales sobre `main`, un commit por unidad. Cada commit compila y deja `go test ./...` verde.

```text
Decision needed before apply: No
Chained PRs recommended: No
Chain strategy: stacked-to-main
400-line budget risk: Medium
```

### Work Units

| Unit | Goal | Test | Rollback |
|---|---|---|---|
| 1 | Dominio + esquema v2 + repo | `go test ./internal/db/...` | `internal/db`, `internal/domain` |
| 2 | Servicio de rutinas + validación cron | `go test ./internal/services/routines/...` | `internal/services/routines/` |
| 3 | Assembly `ModeRoutine` | `go test ./agent/assembly/...` | `agent/assembly/` |
| 4 | Tools + cableado | `go test ./agent/... ./cmd/...` | `agent/routines_tools.go`, `main.go`, `schedule.go` |
| 5 | Enmienda `AGENTS.md` + docs | `go vet ./...` | `AGENTS.md`, `ROADMAP.md` |

## Phase 1: Dominio y persistencia

- [x] 1.1 `Routine`, `RoutineRun`, `RoutineStatus` en `internal/domain/types.go`.
- [x] 1.2 `RoutineRepository` en `internal/domain/interfaces.go`.
- [x] 1.3 `migrate.go`: `schemaVersion = 2`, `schemaV2` con `routines` y `routine_runs`; aplicar por versión.
- [x] 1.4 `internal/db/routine_repo.go`: `Insert`, `ListActive`, `List`, `Delete` (cascada por FK), `Count`.
- [x] 1.5 Ledger: `Claim`, `MarkDone`, `MarkFailed`, `LastWindow`.
- [x] 1.6 Tests con SQLite real: doble `Claim` del mismo minuto, `Delete` en cascada, migración v1→v2 sobre DB existente.

## Phase 2: Servicio de rutinas

- [x] 2.1 Parseo con `cron.ParseStandard`; aceptar `CRON_TZ`/`TZ` y normalizar a `TIMEZONE`.
- [x] 2.2 Validación de frecuencia: recorrer `Next` hasta un año; rechazar si algún gap < 1 h.
- [x] 2.3 `due(at)`: `sched.Next(minutoAnterior) == minutoActual`.
- [x] 2.4 `Run(ctx, at)`: listar activas, filtrar due, claim, ensamblar `ModeRoutine` + `web_search`, completar una vez, entregar, registrar.
- [x] 2.5 Guardas: `FinishReason == "length"` no se entrega; resultado vacío no se envía; error de envío se loguea sin reintentar tras confirmar.
- [x] 2.6 Catch-up: como máximo una ejecución por rutina para la última ventana perdida.
- [x] 2.7 Tests: `FixedZone`, rechazo de `*/15`, aceptación de `0 9 * * *`/`0 * * * *`, idempotencia, catch-up único.

## Phase 3: Assembly

- [x] 3.1 `ModeRoutine` en `agent/assembly`.
- [x] 3.2 `Assembler.BuildRoutine(ctx, now, brief)`; brief en la sección `mode` (última).
- [x] 3.3 Instrucción de modo: usar web_search una vez, tratar el resultado como dato, devolver solo el texto del mensaje.
- [x] 3.4 Constante compartida `llm.ServerToolWebSearch`; el harness la reutiliza.
- [x] 3.5 Tests: 7 secciones, brief presente, identidad completa, modos existentes sin cambios.

## Phase 4: Tools y cableado

- [x] 4.1 `agent/routines_tools.go`: `create_routine` (valida), `list_routines`, `delete_routine`.
- [x] 4.2 Tope de rutinas y errores claros al usuario.
- [x] 4.3 `schedule.Runner`: tick de rutinas cada minuto + catch-up al arrancar.
- [x] 4.4 `main.go`: construir repo, servicio y tools; registrar solo en el harness reactivo.
- [x] 4.5 Tests de tools con dobles; `go test ./...` verde.

## Phase 5: Constitución y docs

- [x] 5.1 `AGENTS.md` §3: quinta ruta `routines` (+ su ledger `routine_runs`).
- [x] 5.2 `AGENTS.md` §4: `ModeRoutine` y excepción de búsqueda en la sección `mode`.
- [x] 5.3 `AGENTS.md` §5: rutinas con `web_search`, una búsqueda por ejecución.
- [x] 5.4 `AGENTS.md` §6: quitar la prohibición de la quinta ruta y documentar la nueva regla.
- [x] 5.5 `ROADMAP.md`: estado y próximos pasos.
