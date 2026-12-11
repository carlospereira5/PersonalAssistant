# Proposal: Routines

## Intent

El usuario quiere poder decir *"todos los días a las 9 mandame recomendaciones de desayunos buscadadas en internet"* y que eso se convierta en una **rutina durable** que dispara sola. Hoy el único disparador automático es el tick proactivo, donde **decide el modelo**; una rutina es una acción **pedida por el usuario** con una hora exacta.

Reqiere una enmienda constitucional deliberada: una **quinta ruta de escritura** (`routines`) y un **modo nuevo** con búsqueda web, que hoy está prohibida en todo lo que no sea el harness reactivo.

## Scope

### In Scope
- Quinta ruta `routines`: tabla `STRICT`, migración **aditiva** (v1→v2, solo tablas nuevas).
- Cron completo de 5 campos + descriptores (`@daily`, `@weekly`, …) con `CRON_TZ`, vía parser `robfig/cron/v3` (solo parseo, sin su runner).
- `ModeRoutine`: instrucción de modo que lleva el *brief* de la rutina; búsqueda web habilitada **solo acá**, una búsqueda por ejecución.
- Ledger `routine_runs` para idempotencia: una ejecución por rutina por ventana de cron.
- Tools reactivos: `create_routine`, `list_routines`, `delete_routine`.
- Disparo **determinista** (sin `SKIP`), entrega por `Outbound`, registro del mensaje.
- Catch-up de arranque: **como máximo una** ejecución por rutina para ventanas perdidas.
- Enmienda de `AGENTS.md` (§3 quinta ruta, §4 modo, §5 excepción de búsqueda, §6).

### Out of Scope
- Editar/pausar/reanudar rutinas (solo crear, listar, borrar).
- Múltiples destinatarios o multi-usuario.
- Ejecutar tools arbitrarias dentro de una rutina (solo prompt + búsqueda).
- Historial visible de ejecuciones.

## Capabilities

### New Capabilities
- `routines`: rutinas recurrentes durables, parseo de cron, disparo determinista, ledger de ejecuciones.

### Modified Capabilities
- `context-assembly`: se agrega `ModeRoutine`; las siete secciones se conservan y el brief de la rutina viaja en la sección `mode`.

## Approach

- `internal/services/routines.Service.Run(ctx, at)`: recorre rutinas activas, determina "vencida" comparando `Schedule.Next(minuto anterior)` con el minuto actual, hace claim de `routine_runs(routine_id, window_start)`, ensambla `ModeRoutine` con búsqueda, completa una vez con tope de tokens, entrega y registra.
- Parseo con `cron.ParseStandard`; `CRON_TZ` aceptado y normalizado a `TIMEZONE`.
- Migración **sin tocar `messages`**: el mensaje de rutina se guarda como `mode='proactive'` (habla del agente) y `routine_runs.message_id` guarda la traza real. Evita reconstruir una tabla append-only.
- `schedule.Runner` suma un tick de rutinas cada minuto; el catch-up corre una vez por rutina vencida.
- Tools de rutinas se registran solo en el harness reactivo; el tick nunca las ve.

## Affected Areas

| Area | Impact | Description |
|------|--------|-------------|
| `internal/db/migrate.go` | Modified | v2: `routines`, `routine_runs` (aditivo) |
| `internal/db/routine_repo.go` | New | Repositorio de rutinas y ejecuciones |
| `internal/domain/{types,interfaces}.go` | Modified | `Routine`, `RoutineRun`, `RoutineRepository` |
| `internal/services/routines/` | New | Tick de rutinas + catch-up |
| `agent/assembly/assembler.go` | Modified | `ModeRoutine` + brief en sección `mode` |
| `agent/routines_tools.go` | New | `create/list/delete_routine` |
| `internal/services/schedule/schedule.go` | Modified | Tick de rutinas cada minuto |
| `cmd/assistant/main.go` | Modified | Cableado y registro de tools |
| `AGENTS.md` | Modified | Enmienda constitucional |

## Risks

| Risk | Likelihood | Mitigation |
|------|------------|------------|
| Costo por expresiones frecuentes | Med | Rail: mínimo 1 h entre disparos al crear; 1 búsqueda/ejecución; tope de rutinas; `MaxTokens` |
| Doble envío tras reinicio | Med | Claim en `routine_runs` por ventana; catch-up una sola vez |
| Inyección desde web | Low | Resultado tratado como `untrusted` en la instrucción de modo |
| Cron/DST | Low | `Schedule.Next` maneja DST; evaluación en `TIMEZONE` |

## Rollback Plan

- Migración aditiva: `DROP TABLE routine_runs, routines` deja la DB válida; no se tocó `messages`.
- Código: borrar `internal/services/routines/`, `agent/routines_tools.go`, `routine_repo.go` y revertir el cableado; revertir `AGENTS.md`.
- La propuesta vieja #338 (Aria Gen2) es stale: **no** se reutiliza.

## Dependencies

- `github.com/robfig/cron/v3` (solo el parser).

## Success Criteria

- [ ] `create_routine` valida un cron completo y lo persiste; el agente lo crea desde lenguaje natural.
- [ ] La rutina dispara en el minuto exacto, una vez por ventana, entrega con búsqueda y registra `routine_runs`.
- [ ] Reinicio a mitad de ventana no duplica; una ventana perdida se recupera una sola vez.
- [ ] Expresiones inválidas o demasiado frecuentes se rechazan con error claro.
- [ ] `go test ./...` verde y `AGENTS.md` enmendado en el mismo commit.
