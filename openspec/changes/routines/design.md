# Design: Routines

## Technical Approach

Base verde (114 tests). `routines` es aditivo: no se toca el esquema existente salvo agregar dos tablas nuevas (`user_version` 1→2). El único punto delicado es `messages`, que es append-only con `CHECK(mode IN ('reactive','proactive'))` y **no se reconstruye**: el mensaje de una rutina se guarda con `mode='proactive'` y la traza real vive en `routine_runs.message_id`.

El disparo reutiliza el reloj de un minuto que ya existe (`tickEvery` + `schedule.Runner.Tick`). No se introduce un segundo scheduler.

## Architecture Decisions

| # | Decisión | Alternativas | Rationale |
|---|---|---|---|
| D1 | Parser `robfig/cron/v3` **solo** (`cron.ParseStandard` + `Schedule.Next`) | Escribir un parser propio; usar el runner de la lib | Cron completo con rangos/pasos/listas/descriptores ya probado. El reloj de un minuto sigue siendo el disparador |
| D2 | No reconstruir `messages`; guardar el mensaje de rutina como `proactive` | Rebuild de la tabla con copy para agregar `'routine'` al CHECK | `messages` es append-only (§3). Un rebuild rompe la garantía; `routine_runs.message_id` da la traza |
| D3 | `routine_runs(routine_id, window_start)` PK, claim antes de inferir | Reusar `tick_runs(kind, window_start)` | `tick_runs` no distingue varias rutinas en el mismo minuto |
| D4 | `ModeRoutine` vía `Assembler.BuildRoutine(ctx, now, brief)` | Meter el brief como sección nueva | Las siete secciones son contrato; el brief va en `mode`, que ya es la sección volátil final |
| D5 | El nombre del server-tool de búsqueda vive en `agent/llm` (`llm.ServerToolWebSearch`) y lo referencian harness y rutinas | Importar `agent` desde `internal/services/routines` | Evita acoplar un servicio al paquete raíz del harness |
| D6 | Disparo determinista, sin `SKIP`, sin cupo proactivo | Reusar la decisión del modelo y el cupo | Es una acción pedida por el usuario, no una interrupción decidida por el agente |
| D7 | Validación de frecuencia recorriendo `Next` hasta un año, rechazando si algún gap < 1 h | Chequear solo el primer gap | Las listas (`0 8,9 * * *`) tienen gaps distintos; el mínimo real exige mirar varios |
| D8 | Catch-up: una ejecución por rutina para la última ventana perdida | Una por minuto perdido | Mismo principio que el tick horario: tres horas perdidas no son tres mensajes |

## Data Flow

```
Creación (reactivo):
  usuario → harness → tool create_routine → parse+validar → repo.Insert(routine) → confirmación

Disparo (cada minuto):
  schedule.Tick → routines.Run(at)
    para cada rutina activa:
      due := sched.Next(minutoAnterior) == minutoActual
      si due: claim routine_runs(id, minutoActual)
        → BuildRoutine(brief) + web_search (1x)
        → Complete(maxTokens)
        → Outbound(mensaje)
        → record messages(mode=proactive) + routine_runs.message_id, status=done

Catch-up (arranque):
  para cada rutina: última ventana programada en [last_run_at, ahora] → ejecutar una vez
```

## Schema (migración v2, aditiva)

```sql
CREATE TABLE routines (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  cron_expr   TEXT NOT NULL,
  prompt      TEXT NOT NULL,
  status      TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','paused')),
  created_at  TEXT NOT NULL,
  last_run_at TEXT,
  last_error  TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE routine_runs (
  routine_id   INTEGER NOT NULL,
  window_start TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'running'
               CHECK(status IN ('running','done','failed')),
  started_at   TEXT NOT NULL,
  finished_at  TEXT,
  error        TEXT NOT NULL DEFAULT '',
  message_id   INTEGER,
  PRIMARY KEY (routine_id, window_start)
) STRICT;

CREATE INDEX idx_routine_runs_window ON routine_runs(window_start);
```

`Migrate` pasa de aplicar solo `schemaV1` a aplicar `schemaV1` si `current < 1` y `schemaV2` si `current < 2`, en la misma transacción.

## Interfaces / Contracts

```go
// dominio
type RoutineStatus string // "active" | "paused"
type Routine struct {
    ID, Name, CronExpr, Prompt string
    Status    RoutineStatus
    CreatedAt time.Time
    LastRunAt *time.Time
    LastError string
}
type RoutineRepository interface {
    Insert(ctx, Routine) (int64, error)
    ListActive(ctx) ([]Routine, error)
    List(ctx) ([]Routine, error)
    Delete(ctx, id int64) error
    Count(ctx) (int, error)
    // ledger
    Claim(ctx, routineID int64, window time.Time) (bool, error)
    MarkDone(ctx, routineID int64, window time.Time, messageID int64) error
    MarkFailed(ctx, routineID int64, window time.Time, cause string) error
    LastWindow(ctx, routineID int64) (*time.Time, error)
}

// ensamblador
type RoutineBrief struct { Name, Prompt string }
func (a *Assembler) BuildRoutine(ctx, now time.Time, brief RoutineBrief) (string, error)
```

## File Changes

| File | Action | Description |
|---|---|---|
| `internal/db/migrate.go` | Modify | v2: `routines`, `routine_runs`; `schemaVersion=2` |
| `internal/db/routine_repo.go` | Create | Repo de rutinas + ledger de ejecuciones |
| `internal/domain/types.go` | Modify | `Routine`, `RoutineRun`, `RoutineStatus` |
| `internal/domain/interfaces.go` | Modify | `RoutineRepository` |
| `internal/services/routines/service.go` | Create | `Run(at)` + catch-up + validación de cron |
| `agent/assembly/assembler.go` | Modify | `ModeRoutine` + `BuildRoutine` + brief en `mode` |
| `agent/llm/complete.go` (o `types.go`) | Modify | `ServerToolWebSearch` como constante compartida |
| `agent/routines_tools.go` | Create | `create_routine`, `list_routines`, `delete_routine` |
| `internal/services/schedule/schedule.go` | Modify | tick de rutinas cada minuto + catch-up |
| `cmd/assistant/main.go` | Modify | cableado y registro de tools |
| `AGENTS.md` | Modify | enmienda §3/§4/§5/§6 |

## Testing Strategy

| Capa | Qué | Cómo |
|---|---|---|
| Unit | Parser + validación de frecuencia | `FixedZone`; `*/15` rechazado, `0 9 * * *` aceptado, `CRON_TZ` normalizado |
| Unit | Idempotencia | SQLite real; doble `Claim` mismo minuto → segundo `false` |
| Unit | Due detection | `Next(minutoAnterior) == minutoActual` en varios patrones |
| Unit | Catch-up | ventana perdida ejecuta una vez, no por minuto |
| Unit | Assembler `ModeRoutine` | 7 secciones, brief en `mode`, sin recortar identidad |
| Integration | Disparo completo | `Completion` doble + `Outbound` que captura; mensaje y `routine_runs` enlazados |
| Unit | Tools | `create_routine` valida y persiste; `delete_routine` borra runs |

## Threat Matrix

| Amenaza | Riesgo | Mitigación |
|---|---|---|
| Inyección vía web | Alto | Resultado `untrusted`; no escribe identidad/perfil |
| Costo por cron frecuente | Med | Validación ≥1 h; 1 búsqueda/ejecución; tope de rutinas; `MaxTokens` |
| Doble envío | Med | `routine_runs` PK por ventana |

## Open Questions

- [ ] Tope de rutinas por usuario (propuesto: 20) y modelo de rutinas (mismo que reactivo).
- [ ] ¿`delete_routine` borra también su historial de `routine_runs`? Propuesto: sí, en la misma transacción.
