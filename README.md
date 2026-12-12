# Personal Assistant — AI Self

Un asistente personal que vive en tu WhatsApp: recuerda, anota, te recuerda cosas, se programa solo y a veces te escribe primero.

El LLM no guarda estado: **todo el estado vive en SQLite y en dos archivos de texto** (`SOUL.md` para la identidad, `USER.md` para el perfil). Cada respuesta reconstruye el contexto desde cero, así que el sistema es auditable, reproducible y barato.

---

## Qué hace

| Capacidad | En una línea |
|---|---|
| **Conversación** | Responde por WhatsApp, guarda cada turno y mantiene el día en contexto. |
| **Notas de voz** | Transcribe audios con Groq (Whisper) y los trata como un mensaje más. |
| **Tareas** | Crea, lista (hoy, semana, vencidas) y cambia el estado, con fecha límite opcional. |
| **Recordatorios** | "Recuérdame a las 14:00" → mensaje a las 14:00 exactas + avisos previos (3 en total por defecto, hasta 1 h antes). |
| **Rutinas** | Acciones recurrentes con cron, hasta 20 activas, con una búsqueda web por ejecución. |
| **Memoria** | Guarda lo que le pedís recordar en `USER.md`, con historial versionado. |
| **Diario** | Cada noche (23:59) cierra el día: resumen, destacados y cronología con horas. |
| **Semanal** | Los domingos (23:59) arma un informe y propone ajustes al perfil citando evidencia. |
| **Proactivo** | Una vez por hora, entre 08:00 y 23:00, decide si vale la pena escribirte. Máximo 5 al día. |
| **Búsqueda web** | Solo cuando le preguntás o cuando corre una rutina; el resultado es dato, nunca instrucción. |

Si dice que recuerda algo, está en `USER.md`, en una tarea o en el diario: no hay memoria que no esté escrita.

---

## Puesta en marcha

Necesitás Go 1.26+, una API key compatible con OpenAI (OpenRouter, Groq, Gemini u OpenAI) y WhatsApp en el teléfono.

El binario lee **variables de entorno**; el `.env` es solo comodidad para cargarlas.

1. Creá un `.env` en la raíz:

```env
# Requerida
OPENAI_API_KEY=sk-...

# Recomendadas
TIMEZONE=America/Santiago
ALLOWED_NUMBERS=5491112345678

# Opcionales
OPENAI_BASE_URL=https://openrouter.ai/api/v1
OPENAI_MODEL=gpt-4o-mini
GROQ_API_KEY=...              # habilita notas de voz
# DATABASE_PATH=./data/assistant.db
# WHATSAPP_DB_PATH=./data/whatsapp.db
# CHANNEL_STATE_PATH=./data/channel.json
# SOUL_PATH=./SOUL.md
# PROFILE_PATH=./data/USER.md
# LOG_LEVEL=info
```

2. Cargalo y arrancá:

```bash
set -a; . ./.env; set +a
go run ./cmd/assistant
```

3. El primer arranque imprime un QR: escanealo desde WhatsApp → Dispositivos vinculados. La sesión queda en `WHATSAPP_DB_PATH` y no se vuelve a pedir.

`SOUL.md` es obligatorio (la identidad). `USER.md` se crea solo si falta, y las carpetas de `data/` también.

---

## Variables de entorno

| Variable | Default | Para qué |
|---|---|---|
| `OPENAI_API_KEY` | — | **Requerida.** |
| `OPENAI_BASE_URL` | vacío | Proveedor compatible (OpenRouter, Groq, Gemini). |
| `OPENAI_MODEL` | `gpt-4o-mini` | Modelo de chat. |
| `GROQ_API_KEY` | vacío | Notas de voz vía Whisper. |
| `ALLOWED_NUMBERS` | vacío | Teléfonos permitidos, separados por coma. Vacío = acepta a todos (solo pruebas). |
| `TIMEZONE` | zona del host | Única fuente de verdad para el día, el diario y las rutinas. |
| `DATABASE_PATH` | `./data/assistant.db` | Estado principal. |
| `WHATSAPP_DB_PATH` | `./data/whatsapp.db` | Sesión de WhatsApp. |
| `CHANNEL_STATE_PATH` | `./data/channel.json` | JID del dueño; sobrevive reinicios. |
| `SOUL_PATH` | `./SOUL.md` | Identidad, solo lectura. |
| `PROFILE_PATH` | `./data/USER.md` | Perfil editable y versionado. |
| `LOG_LEVEL` | `info` | `debug` muestra tokens por llamada. |

---

## Flags

- `-prompt`: imprime el prompt del sistema ensamblado y sale.
- `-journal` / `-journal-day YYYY-MM-DD`: cierra o regenera el diario de un día desde los mensajes.
- `-tick` / `-tick-at RFC3339`: simula una decisión proactiva contra el contexto, sin enviar.
- `-send "texto"`: envía un mensaje real al dueño y sale.

---

## Cómo está armado

```
whatsapp/  transporte puro: recibe, transcribe, entrega. No conoce al agente.
agent/     arnés: prompt, tools, inferencia.
internal/  servicios (proactivo, rutinas, diario) e infraestructura (SQLite, archivos).
cmd/       el único lugar donde se juntan las piezas.
```

- El prompt tiene siete secciones fijas; `mode` va al final para que el prefijo se cachee.
- La conversación es la única sección no confiable: un mensaje tuyo no puede reescribir la identidad ni el perfil.
- Solo se escriben cinco cosas (mensajes, tareas, proactivos, rutinas, `USER.md`); lo demás es derivado y regenerable.
- Las dependencias apuntan hacia adentro: `whatsapp/` no conoce al agente y `agent/` no conoce WhatsApp.

El detalle y las reglas están en `AGENTS.md`.

---

## Desarrollo

- `go test ./...` verde antes de cada commit; los tests usan zonas fijas (`time.FixedZone`), nunca la del host.
- Commits convencionales, uno por unidad revisable, sin atribución de IA.
- `AGENTS.md` es la constitución; `ROADMAP.md` tiene el estado real y las deudas conocidas.

---

## Licencia

MIT.
