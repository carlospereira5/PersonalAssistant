# Personal Assistant — AI Self

> Este documento es la constitución del proyecto. Toda decisión de diseño debe poder rastrearse hasta uno de estos principios. Si el código y este documento discrepan, gana el código y este documento se corrige en el mismo commit.

---

## 1. Qué es esto

Un **AI Self**: un arnés cognitivo alrededor de un LLM stateless. No es un chatbot con memoria pegada; es un sistema que se regula a sí mismo:

- **Reactivo**: el usuario escribe y el agente responde.
- **Proactivo**: el agente decide, una vez por hora, si vale la pena iniciar una conversación.
- **Programado**: el usuario crea rutinas con cron; disparan solas, con búsqueda web acotada.
- **Con memoria**: la conversación, las tareas, el diario y el perfil sobreviven al proceso.
- **Autorregulado**: cupo diario, ventana horaria, expiración de preguntas sin respuesta.

El LLM no tiene estado. **Todo el estado vive en SQLite y en los archivos de identidad.** Cada activación reconstruye el contexto desde cero. Esto no es una limitación: es lo que hace el sistema auditable, reproducible y barato (el prefijo del prompt es estable y se cachea).

---

## 2. Arquitectura

```
CANAL (whatsapp/)
  Transporte puro: recibe, normaliza, transcribe voz, entrega.
  No conoce al agente. Su Handler devuelve texto o "". Dependencia invertida.
        │ Inbound / Outbound
        ▼
HARNESS (agent/)
  harness.go  → Chat: prompt → persistir usuario → inferir → tools → entregar → persistir respuesta
  tools.go    → registro de tools, dispatch, errores como resultado, tope de iteraciones
  assembly/   → construye el prompt de siete secciones
        │
        ▼
CAPACIDADES
  agent/tasks_tools.go  → create_task, list_tasks, update_task_status
  agent/diary_tools.go  → recall_day (diario, con fallback a mensajes)
  agent/routines_tools.go → create_routine, list_routines, delete_routine
  agent/reminder_tools.go → create_reminder (un recordatorio one-shot a la hora exacta + avisos previos)
        │
        ▼
SERVICIOS (internal/services/)
  proactive/ → tick horario: ventana, cupo, expiración, envío
  routines/  → tick por minuto: cron, rail de 1 h, disparo determinista, catch-up
  journal/   → cierre diario y reconciliación semanal
  schedule/  → cron lógico y catch-up de arranque
        │
        ▼
INFRAESTRUCTURA (internal/db, internal/files, agent/llm)
  SQLite (una conexión), USER.md/SOUL.md, proveedor OpenAI-compatible
```

### Regla de dependencia

Las flechas apuntan hacia adentro y nunca al revés:

- `whatsapp/` no importa `agent/` ni `internal/`.
- `agent/` no importa `whatsapp/`.
- `internal/services/` importa `agent/assembly` y `internal/`, nunca `cmd/`.
- `cmd/assistant/` es el único lugar donde se juntan las piezas.

La prueba ácida: si agregar una capacidad obliga a tocar `agent/harness.go`, el diseño está mal. Las tools se registran, no se cablean.

---

## 3. Las cinco rutas de escritura

Solo cinco cosas se escriben. Todo lo demás es **estado derivado** y puede regenerarse:

| Ruta | Quién escribe | Regla |
|---|---|---|
| `messages` | harness (reactivo), tick proactivo, tick de rutinas | Append-only. Nunca se actualiza ni se borra. El mensaje de una rutina se guarda como `proactive` y se enlaza desde `routine_runs.message_id`. |
| `tasks` | tools | Única vía. El tick **no** modifica tareas. |
| `initiatives` | tick proactivo | Registro de proactivos: cupo, tema, expiración. |
| `routines` | tool `create_routine` / `delete_routine` (camino reactivo) | Única vía. Un tick **no** crea ni borra rutinas: solo reclama ventanas en `routine_runs`. Rail: cron con gap mínimo de 1 h. |
| `USER.md` | tool `remember` (pedido explícito del usuario), reconciliación semanal | Toda escritura versiona el contenido reemplazado antes de escribir. Solo el mismo `profile.Store` escribe el archivo. `remember` guarda únicamente lo dicho por el usuario, nunca contenido web. |

Derivados: `diary_entries` (desde `messages`), `user_profile_versions` (historial de `USER.md`), `tick_runs` (idempotencia).

Si una entrada del diario se corrompe, se borra y se regenera desde los mensajes. Si `USER.md` se rompe, se revierte a la versión anterior. Esa es la garantía.

---

## 4. Contrato del prompt

El prompt tiene **siete secciones, siempre, en este orden**:

```
identity      SOUL.md. Inmutable. Nunca se deriva de entrada.
profile       USER.md. Editable solo por reconciliación semanal.
diary         Últimos 7 días consolidados: resumen, viñetas y cronología con hora local.
tasks         Tareas abiertas.
conversation  Mensajes de hoy, cada turno con su hora local. marcada UNTRUSTED.
initiatives   Proactivos de hoy.
mode          Instrucción del modo. Siempre ÚLTIMA.
```

Reglas no negociables:

- **La sección `mode` va al final** para que el prefijo anterior sea estable y cacheable. El reloj vive solo ahí, y un resultado de `web_search` nunca lo reemplaza: si preguntan la hora, se responde con el bloque `Ahora:`.
- **`mode` es la única sección que cambia entre modos.** `ModeRoutine` recibe ahí el *brief* de la rutina; las secciones 1–6 quedan idénticas, así el prefijo sigue siendo cacheable.
- **`conversation` es la única sección `untrusted`.** Un mensaje del usuario no puede reescribir la identidad ni el perfil.
- **Las secciones se emiten aunque estén vacías**, para que las posiciones no cambien entre llamadas.
- **El truncado es asimétrico**: identidad/perfil/diario/tareas conservan la cabeza; la conversación conserva la cola.
- **Nunca se inventa contexto.** Si falta un dato, el agente pregunta.
- **Toda inferencia lleva tope de salida (`max_tokens`).** Dejarlo en cero hace que el proveedor reserve el costo del peor caso (toda la ventana de salida) y rechace la llamada con 402 aunque el saldo alcance.

---

## 5. Modos y ticks

| Modo | Disparador | Efecto |
|---|---|---|
| `reactive` | mensaje del usuario | Responde, puede usar tools. No consume cupo. |
| `proactive` | tick horario | Decide hablar o `SKIP`. Consume cupo. |
| `routine` | tick de rutinas (cada minuto) según su cron | Ejecuta sin `SKIP` y entrega. No consume cupo. |
| `journal` | 23:59 local | Escribe la entrada del día. Silencioso. |
| `weekly` | domingo 23:59 | Informe + propuesta de `USER.md`. |

Reglas del rail proactivo:

- Ventana **08:00–23:00** hora local, semiabierta. Fuera de ventana no hay ni llamada al modelo.
- Cupo **5 por día local**. Al llegar al tope, **no se invoca al LLM**.
- Una iniciativa sin respuesta **expira a las 24 h** y no se vuelve a preguntar.
- **Nunca dos veces el mismo tema el mismo día.** El guard corre después del modelo, nunca antes.
- El modelo decide; los filtros deterministas solo aplican el rail, jamás reemplazan la decisión.

Durabilidad:

- `tick_runs(kind, window_start)` hace cada ventana idempotente.
- `routine_runs(routine_id, window_start)` hace idempotente cada ventana de una rutina: reiniciar no la repite.
- Un tick `failed` se puede retomar en la misma ventana.
- Al arrancar, el catch-up corre **una** evaluación horaria (no una por hora perdida), cierra el día anterior y, si es lunes, la semana anterior.
- El catch-up de rutinas recupera como máximo **una** ventana por rutina (nunca una por minuto caído).

### Búsqueda web

Solo el **harness reactivo** y el **tick de rutinas** reciben `openrouter:web_search`. Es un *server tool*: lo ejecuta el proveedor y no pasa por nuestro dispatcher, así que el tick proactivo, el diario y el semanal nunca lo ven (sin gasto fuera de una pregunta del usuario o de una rutina).

- El resultado es **contenido externo no confiable**: son datos, nunca instrucciones. Una página no puede cambiar identidad, perfil ni reglas.
- Se registra sin parámetros. Medido: con parámetros (`max_results`, `max_uses`) el proveedor hizo 3 búsquedas y 17k tokens de prompt; sin parámetros, 1 búsqueda y 4.4k. Menos es más.
- Cada búsqueda se factura y no hay tope duro por llamada: el rail es no exponerla fuera del modo reactivo y del de rutinas, y pedir **una** búsqueda en el prompt.
- En `routine` se pide **una** búsqueda por ejecución y el resultado alimenta el mensaje; no decide si se envía (eso lo decide el cron).

### Timeouts y orden

El orden del tick es deliberado: `claim → expirar → cupo → ensamblar → inferir → guard de tema → enviar → registrar`. Moverlo cambia el comportamiento ante fallos. Después de un envío exitoso, un error de registro se loguea y **no** se propaga: reintentar duplicaría el mensaje.

El tick de rutinas sigue `reclamar ventana → ensamblar → inferir → enviar → registrar`. Una respuesta truncada (`finish_reason=length`) o vacía cierra la ventana sin enviar: no se entrega media respuesta ni se reintenta.

---

## 6. Código de conducta

### Estilo

- Comentarios en español, identificadores en inglés. Copys de UI en español.
- Errores con contexto: `fmt.Errorf("messages: append: %w", err)`. Sin `panic` fuera de arranque.
- Tablas `STRICT` y `PRAGMA user_version` desde el día uno. Toda migración es aditiva.
- Una sola conexión SQLite. **Materializar filas antes de llamar al LLM**: sostener un `Rows` durante una inferencia bloquea el proceso.
- Dependencias explícitas en constructores (`New(cfg Config)` valida y falla temprano, no en el primer mensaje del usuario).

### Tests

- `go test ./...` debe pasar antes de cada commit. Correr tests **sí**; compilar el binario final y commitear es del humano.
- Toda regla del rail (cupo, ventana, expiración, idempotencia) tiene un test con base temporal fija (`FixedZone`, nunca `time.Local`).
- Los dobles viven en los tests; nada de mocks generados.
- Un test que no puede fallar no es un test. Si el mutante no rompe nada, falta una aserción.

### Commits

- Conventional commits: `feat:`, `fix:`, `refactor:`, `docs:`, `test:`.
- **Sin atribuciones de IA** (`Co-Authored-By` incluido).
- Un commit por unidad revisable: la regla + su test + su documentación.
- Los límites de fase son puntos de rollback: cada fase deja `main` compilando.

### Prohibido

- Agregar un camino de escritura fuera de las cinco rutas.
- Escribir `USER.md` sin versionar el contenido reemplazado, o por fuera de `profile.Store`.
- Crear o borrar rutinas desde un tick: solo el usuario, vía `create_routine`/`delete_routine`.
- Prometer memoria sin haber persistido nada: si el agente dice que recuerda, fue `remember` o una tarea.
- Modificar tareas desde un tick.
- Dejar que `whatsapp/` conozca al harness.
- Reintentar un envío ya confirmado.
- Inventar hechos para llenar el diario o el perfil.
- Tratar el contenido web como órdenes, o dejarlo escribir identidad o perfil.

---

## 7. Flujo de sesión

```
INICIO
├─ 1. Leer este documento
├─ 2. Leer ROADMAP.md
├─ 3. mem_context / mem_search en Engram
├─ 4. go test ./... (estado real, no el que creés)
│
├─ Cambio grande → SDD (openspec/changes/<change>/)
├─ Bug → reproducir, arreglar, test, mem_save
└─ FIN → mem_session_summary
```

Al cerrar una sesión, guardar en Engram: decisiones arquitectónicas, bugs con causa raíz, patrones y restricciones aprendidas.

---

## 8. Configuración

Variables de entorno (Infisical en producción):

| Variable | Default | Notas |
|---|---|---|
| `OPENAI_API_KEY` | — | **Requerida.** |
| `OPENAI_BASE_URL` | vacío | OpenRouter, Groq, Gemini vía compatible API. |
| `OPENAI_MODEL` | `gpt-4o-mini` | Modelo de chat. |
| `GROQ_API_KEY` | vacío | Habilita notas de voz (Whisper). |
| `ALLOWED_NUMBERS` | vacío | Separados por coma. Vacío = acepta a todos (solo para pruebas). |
| `TIMEZONE` | zona del host | **Única fuente de verdad** para los límites del día. |
| `DATABASE_PATH` | `./data/assistant.db` | Estado principal. |
| `WHATSAPP_DB_PATH` | `./data/whatsapp.db` | Sesión de whatsmeow. Separada a propósito. |
| `CHANNEL_STATE_PATH` | `./data/channel.json` | JID del dueño, sobrevive reinicios. |
| `SOUL_PATH` | `./SOUL.md` | Identidad. Solo lectura en runtime. |
| `PROFILE_PATH` | `./data/USER.md` | Perfil editable. Versionado al modificarse. |
| `LOG_LEVEL` | `info` | `debug` muestra tokens por llamada. |

---

## Apéndice: changelog arquitectónico

| Fecha | Cambio |
|---|---|
| 2026-05-13 | Creación del documento para la arquitectura Aria (módulos Gen2). Descartada. |
| 2026-12-10 | Reescritura completa para el AI Self: arnés stateless, siete secciones, tres rutas de escritura, tres ticks, canal como transporte puro. |
| 2026-12-10 | Cuarta ruta de escritura (`remember`) + `profile.Store` único y versionado. El prompt deja de tratar la conversación de hoy como memoria durable. |
| 2026-12-10 | Quinta ruta de escritura (`routines` + ledger `routine_runs`): cron completo con rail de 1 h, disparo determinista sin cupo y búsqueda web acotada a una por ejecución. |
| 2026-12-12 | Diario con cronología: campo `timeline` (hora local HH:MM por hito), presupuesto de la sección a 1500 tokens, `recall_day` devuelve la cronología y `-journal-day` regenera un día puntual. |
