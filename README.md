# Personal Assistant — AI Self

Un **AI Self**: un arnés cognitivo alrededor de un LLM *stateless*. No es un chatbot con memoria pegada; es un sistema que se regula a sí mismo.

- **Reactivo**: el usuario escribe y el agente responde.
- **Proactivo**: una vez por hora, el agente decide si inicia una conversación.
- **Programado**: el usuario crea rutinas con `cron`; disparan solas.
- **Con memoria**: conversación, tareas, diario y perfil sobreviven al proceso.
- **Autorregulado**: cupo diario, ventana horaria, expiración de iniciativas sin respuesta.

El LLM no tiene estado. **Todo el estado vive en SQLite y en los archivos de identidad.** Cada activación reconstruye el contexto desde cero: el prefijo del prompt es estable y cacheable, lo que hace al sistema auditable, reproducible y barato.

---

## Qué hace

| Capacidad | Qué permite |
|---|---|
| **Conversación** | Responde por WhatsApp, registra cada turno (append-only) y conserva el día en el contexto. |
| **Tareas** | Crea, lista (hoy/semana/vencidas/sin fecha) y cambia estado de tareas con fecha límite opcional. |
| **Recordatorios** | `create_reminder` expande "recuérdame antes de las HH:MM" en *N* recordatorios one-shot (default 3), espaciados, que nunca se repiten. |
| **Rutinas** | Acciones recurrentes pedidas por el usuario con expresión `cron` (mínimo 1 h entre disparos), búsqueda web acotada y entrega determinista. |
| **Memoria explícita** | `remember` guarda un dato del usuario en `USER.md` al instante, versionado. |
| **Diario** | Cierre diario (23:59) regenerable desde los mensajes; resumen + destacados. |
| **Semanal** | Reconciliación semanal: informe + propuesta de cambios al perfil con evidencia obligatoria. |
| **Búsqueda web** | Solo en modo reactivo y rutinas, una por ejecución; el resultado es dato no confiable, nunca instrucción. |

---

## Arquitectura

```
CANAL (whatsapp/)
  Transporte puro: recibe, normaliza, transcribe voz, entrega.
  No conoce al agente.
        │ Inbound / Outbound
        ▼
HARNESS (agent/)
  harness.go  → Chat: prompt → persistir usuario → inferir → tools → entregar → persistir respuesta
  tools.go    → registro de tools, dispatch, errores como resultado, tope de iteraciones
  assembly/   → construye el prompt de siete secciones
        │
        ▼
CAPACIDADES (agent/*_tools.go)
  tasks, diary, routines, reminder, remember, web_search
        │
        ▼
SERVICIOS (internal/services/)
  proactive/  → tick horario: ventana, cupo, expiración, envío
  routines/   → tick por minuto: cron, rail de 1 h, disparo determinista, catch-up
  journal/    → cierre diario y reconciliación semanal
  schedule/   → cron lógico y catch-up de arranque
        │
        ▼
INFRAESTRUCTURA
  SQLite (una conexión), USER.md/SOUL.md, proveedor OpenAI-compatible
```

### Regla de dependencia

Las flechas apuntan hacia adentro y nunca al revés:

- `whatsapp/` no importa `agent/` ni `internal/`.
- `agent/` no importa `whatsapp/`.
- `internal/services/` importa `agent/assembly` y `internal/`, nunca `cmd/`.
- `cmd/assistant/` es el único lugar donde se juntan las piezas.

La prueba ácida: si agregar una capacidad obliga a tocar `agent/harness.go`, el diseño está mal. Las tools se registran, no se cablean.

### Las cinco rutas de escritura

Solo cinco cosas se escriben. Todo lo demás es estado derivado:

| Ruta | Quién escribe |
|---|---|
| `messages` | harness (reactivo), tick proactivo, tick de rutinas (append-only) |
| `tasks` | tools (única vía; un tick no modifica tareas) |
| `initiatives` | tick proactivo (registro de proactivos: cupo, tema, expiración) |
| `routines` | `create_routine` / `create_reminder` / `delete_routine` (única vía) |
| `USER.md` | `remember` y reconciliación semanal (versionado al reemplazar) |

Derivados: `diary_entries`, `user_profile_versions`, `tick_runs`, `routine_runs`.

### El prompt (siete secciones, siempre en este orden)

`identity → profile → diary → tasks → conversation (untrusted) → initiatives → mode`

- `mode` va al final, para que el prefijo anterior sea estable y cacheable.
- `conversation` es la única sección no confiable: un mensaje del usuario no puede reescribir la identidad ni el perfil.
- Las secciones se emiten aunque estén vacías.
- Truncado asimétrico: todo conserva la cabeza salvo la conversación, que conserva la cola.

---

## Cómo correrlo

```bash
export OPENAI_API_KEY=...          # requerida
export OPENAI_BASE_URL=...         # opcional (OpenRouter, Gemini, etc.)
export OPENAI_MODEL=...            # opcional, default gpt-4o-mini
export GROQ_API_KEY=...            # opcional, notas de voz (Whisper)
export ALLOWED_NUMBERS=54911...    # recomendado en producción (separados por coma)
export TIMEZONE=America/Argentina/Buenos_Aires

go run ./cmd/assistant
```

Primer arranque: imprime un QR en la terminal. Escanéalo con WhatsApp. La sesión queda en `WHATSAPP_DB_PATH`.

### Flags útiles

- `-journal`: cierra el diario de hoy desde los mensajes almacenados y sale (sin WhatsApp).
- `-prompt`: imprime el prompt del sistema ensamblado y sale.
- `-tick`: preview de una decisión proactiva contra el contexto almacenado (sin enviar).
- `-send "<texto>"`: envía un único mensaje de WhatsApp al dueño y sale.

---

## Configuración

| Variable | Default | Notas |
|---|---|---|
| `OPENAI_API_KEY` | — | **Requerida.** |
| `OPENAI_BASE_URL` | vacío | OpenRouter, Groq, Gemini vía API compatible. |
| `OPENAI_MODEL` | `gpt-4o-mini` | Modelo de chat. |
| `GROQ_API_KEY` | vacío | Habilita notas de voz (Whisper). |
| `ALLOWED_NUMBERS` | vacío | Separados por coma. Vacío = acepta a todos (solo pruebas). |
| `TIMEZONE` | zona del host | Única fuente de verdad para los límites del día. |
| `DATABASE_PATH` | `./data/assistant.db` | Estado principal (SQLite). |
| `WHATSAPP_DB_PATH` | `./data/whatsapp.db` | Sesión de whatsmeow, separada a propósito. |
| `CHANNEL_STATE_PATH` | `./data/channel.json` | JID del dueño; sobrevive reinicios. |
| `SOUL_PATH` | `./SOUL.md` | Identidad. Solo lectura en runtime. |
| `PROFILE_PATH` | `./data/USER.md` | Perfil editable. Versionado al modificarse. |
| `LOG_LEVEL` | `info` | `debug` muestra tokens por llamada. |

---

## Cómo está construido

- **Idioma:** Go 1.26+
- **Dependencias clave:** `go-openai` (cliente OpenAI-compatible), `whatsmeow` (WhatsApp), `robfig/cron/v3` (parser de cron), `modernc.org/sqlite` (SQLite puro en Go), `charmbracelet/log` (logs).
- **Tests:** `go test ./...` debe pasar antes de cada commit. Toda regla del rail (cupo, ventana, expiración, idempotencia) tiene test con zona horaria fija (`time.FixedZone`), nunca `time.Local`.
- **Commits:** convencionales (`feat:`, `fix:`, `refactor:`, `docs:`, `test:`), un commit por unidad revisable, **sin atribución de IA**.

---

## Documentación de diseño

- `AGENTS.md` — constitución del proyecto; toda decisión de diseño debe rastrearse hasta ahí.
- `ROADMAP.md` — estado real, deudas conocidas y próximos pasos.
- `SOUL.md` — identidad inmutable del agente en runtime.
- `openspec/changes/` — propuestas, diseños y specs de los cambios (ai-self-v1, routines).

---

## Licencia

MIT — véase `LICENSE`.