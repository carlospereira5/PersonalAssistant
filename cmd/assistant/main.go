// Package main wires the AI Self harness: SQLite, the model, the harness, the
// three ticks and the WhatsApp transport. It owns configuration and startup
// order; behavior lives in agent/ and internal/.
//
// Uso con Infisical:
//
//	infisical run -- go run ./cmd/assistant
//
// O directo con variables de entorno:
//
//	export OPENAI_API_KEY=sk-...
//	export OPENAI_BASE_URL=https://openrouter.ai/api/v1
//	export OPENAI_MODEL=google/gemini-2.5-flash
//	export GROQ_API_KEY=gsk_...          (opcional, para notas de voz)
//	export ALLOWED_NUMBERS=5491112345678
//	export TIMEZONE=America/Argentina/Buenos_Aires
//	go run ./cmd/assistant
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	charm "github.com/charmbracelet/log"
	"github.com/sashabaranov/go-openai"

	"github.com/carlospereira5/PersonalAssistant/agent"
	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	agentllm "github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
	"github.com/carlospereira5/PersonalAssistant/internal/files"
	"github.com/carlospereira5/PersonalAssistant/internal/services/journal"
	"github.com/carlospereira5/PersonalAssistant/internal/services/proactive"
	profilestore "github.com/carlospereira5/PersonalAssistant/internal/services/profile"
	"github.com/carlospereira5/PersonalAssistant/internal/services/routines"
	"github.com/carlospereira5/PersonalAssistant/internal/services/schedule"
	"github.com/carlospereira5/PersonalAssistant/whatsapp"
)

// tickEvery is the background clock. One minute is granular enough for a
// 23:59 close and cheap: the hourly tick is refused by its claim.
const tickEvery = time.Minute

// maxRoutines caps how many routines the user may keep at once.
const maxRoutines = 20

func main() {
	journalOnly := flag.Bool("journal", false, "close a diary entry from the stored messages and exit (no WhatsApp)")
	journalDay := flag.String("journal-day", "", "YYYY-MM-DD local day for -journal (default: today)")
	promptOnly := flag.Bool("prompt", false, "print the assembled reactive system prompt and exit")
	tickOnce := flag.Bool("tick", false, "preview one proactive decision against the stored context and exit (no send)")
	tickAt := flag.String("tick-at", "", "RFC3339 instant to evaluate in -tick (default: now)")
	sendText := flag.String("send", "", "send one real WhatsApp message to the owner and exit")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := newLogger(getEnv("LOG_LEVEL", "info"))

	if err := run(ctx, logger, *journalOnly, *journalDay, *promptOnly, *tickOnce, *tickAt, *sendText); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("Stopped with error", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *charm.Logger, journalOnly bool, journalDay string, promptOnly, tickOnce bool, tickAt, sendText string) error {
	cfg, err := loadConfig(logger)
	if err != nil {
		return err
	}

	// One-off real delivery: connect with the saved session, send one message
	// to the owner and disconnect. Single-session: stop the running bot first.
	if sendText != "" {
		return sendOnce(ctx, logger, cfg, sendText)
	}

	// ── Store ────────────────────────────────────────────────────────────────
	store, err := db.Open(ctx, cfg.dbPath, logger)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	messages := db.NewMessageRepo(store)
	tasks := db.NewTaskRepo(store)
	initiatives := db.NewInitiativeRepo(store)
	diary := db.NewDiaryRepo(store)
	routinesRepo := db.NewRoutineRepo(store)
	ticks := db.NewTickRepo(store)
	profiles := db.NewProfileRepo(store)

	// ── Identity and profile ─────────────────────────────────────────────────
	soul, err := files.Load(cfg.soulPath)
	if err != nil {
		return fmt.Errorf("read %s (the agent identity is required): %w", cfg.soulPath, err)
	}
	if err := seedProfile(cfg.profilePath); err != nil {
		return err
	}
	profile := func(context.Context) (string, error) { return loadOptional(cfg.profilePath) }

	// The one writer of USER.md. The weekly reconciliation and the reactive
	// remember tool both go through it, so versioning lives in one place.
	profileStore, err := profilestore.New(profilestore.Config{
		Path:     cfg.profilePath,
		Versions: profiles,
		Logger:   logger,
	})
	if err != nil {
		return fmt.Errorf("build profile store: %w", err)
	}
	logProfileState(ctx, profileStore, profiles, logger)

	// ── Model ────────────────────────────────────────────────────────────────
	llmConfig := openai.DefaultConfig(cfg.apiKey)
	if cfg.baseURL != "" {
		llmConfig.BaseURL = cfg.baseURL
	}

	var whisperClient *openai.Client
	if cfg.groqKey != "" {
		groqConfig := openai.DefaultConfig(cfg.groqKey)
		groqConfig.BaseURL = "https://api.groq.com/openai/v1"
		whisperClient = openai.NewClientWithConfig(groqConfig)
		logger.Info("Voice notes: Groq Whisper")
	}

	model := agentllm.NewOpenAILLM(openai.NewClientWithConfig(llmConfig), cfg.model, cfg.model, whisperClient)
	logger.Info("Model ready", "model", cfg.model)

	// ── Prompt assembly ──────────────────────────────────────────────────────
	assembler, err := assembly.New(assembly.Sources{
		Soul:        soul,
		Profile:     profile,
		Messages:    messages,
		Tasks:       tasks,
		Initiatives: initiatives,
		Diary:       diary,
		Location:    cfg.loc,
	})
	if err != nil {
		return fmt.Errorf("build assembler: %w", err)
	}

	if promptOnly {
		prompt, err := assembler.Build(ctx, assembly.ModeReactive, time.Now())
		if err != nil {
			return fmt.Errorf("build prompt: %w", err)
		}
		fmt.Println(prompt)
		return nil
	}

	// ── Delivery ─────────────────────────────────────────────────────────────
	delivery := &deliverer{logger: logger.WithPrefix("Deliver")}

	// ── Routine tick ─────────────────────────────────────────────────────────
	// Routines fire deterministically from their cron expression, not from a
	// model decision. The service is also the cron validator the tool uses.
	routineService, err := routines.New(routines.Config{
		Prompts:    assembler,
		Completion: model,
		Routines:   routinesRepo,
		Messages:   messages,
		Outbound:   delivery.Send,
		Location:   cfg.loc,
		Now:        time.Now,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("build routine tick: %w", err)
	}

	// ── Tools ────────────────────────────────────────────────────────────────
	// remember is the fourth write path: explicit user memory, written at once.
	// Routines are the fifth: only the user creates them, from the reactive tool.
	toolList := append(agent.NewTaskTools(tasks, cfg.loc, time.Now),
		agent.NewDiaryTools(diary, messages, cfg.loc)...)
	toolList = append(toolList, agent.NewRoutineTools(routinesRepo, routineService, maxRoutines, time.Now)...)
	// Recordatorios puntuales: N rutinas one-shot antes de una hora. El
	// conteo lo impone la tool, no el modelo.
	toolList = append(toolList, agent.NewReminderTool(routinesRepo, routineService, maxRoutines, cfg.loc, time.Now)...)
	// Solo el harness recibe búsqueda: los ticks nunca la ven, así que no
	// hay gasto de búsquedas fuera de una pregunta del usuario.
	toolList = append(toolList, agent.NewWebSearch())
	toolList = append(toolList, agent.NewRememberTool(profileStore))

	tools, err := agent.NewTools(toolList...)
	if err != nil {
		return fmt.Errorf("build tools: %w", err)
	}

	// ── Harness ──────────────────────────────────────────────────────────────
	harness, err := agent.New(agent.Config{
		Prompts:    assembler,
		Completion: model,
		Tools:      tools,
		Messages:   messages,
		Outbound:   delivery.Send,
		Now:        time.Now,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("build harness: %w", err)
	}

	// ── Ticks ────────────────────────────────────────────────────────────────
	hourly, err := proactive.New(proactive.Config{
		Prompts:     assembler,
		Completion:  model,
		Messages:    messages,
		Initiatives: initiatives,
		Ticks:       ticks,
		Outbound:    delivery.Send,
		Location:    cfg.loc,
		Now:         time.Now,
		Logger:      logger,
	})
	if err != nil {
		return fmt.Errorf("build proactive tick: %w", err)
	}

	// One-off proactive preview: assemble the real prompt and ask the model
	// what it would decide today. No send, no claim, no quota, no writes.
	if tickOnce {
		at := time.Now()
		if tickAt != "" {
			parsed, err := time.Parse(time.RFC3339, tickAt)
			if err != nil {
				return fmt.Errorf("invalid -tick-at (want RFC3339): %w", err)
			}
			at = parsed
		}
		preview, err := hourly.Preview(ctx, at)
		if err != nil {
			return fmt.Errorf("preview tick: %w", err)
		}
		fmt.Println("── PROMPT ──")
		fmt.Println(preview.Prompt)
		fmt.Println("── DECISIÓN ──")
		if preview.Raw == "" {
			fmt.Println("(respuesta vacía)")
		} else {
			fmt.Println(preview.Raw)
		}
		fmt.Println("── RESULTADO ──")
		if preview.WouldSend {
			fmt.Printf("ENVIARÍA: %s\n", preview.Message)
		} else {
			fmt.Printf("NO ENVÍA (%s)\n", preview.Reason)
		}
		fmt.Printf("finish=%s tokens(prompt=%d completion=%d)\n",
			preview.FinishReason, preview.Usage.PromptTokens, preview.Usage.CompletionTokens)
		return nil
	}

	daily, err := journal.NewDaily(journal.DailyConfig{
		Prompts:    assembler,
		Completion: model,
		Messages:   messages,
		Diary:      diary,
		Ticks:      ticks,
		Location:   cfg.loc,
		Now:        time.Now,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("build daily close: %w", err)
	}

	// One-off journal close: rebuild an entry from the stored messages and exit
	// without opening the channel. Regenerate (not Run) so the nightly close
	// still claims the day and rewrites it with the full conversation.
	if journalOnly {
		day := time.Now()
		if journalDay != "" {
			parsed, err := time.ParseInLocation("2006-01-02", journalDay, cfg.loc)
			if err != nil {
				return fmt.Errorf("invalid -journal-day (want YYYY-MM-DD): %w", err)
			}
			day = parsed
		}
		result, err := daily.Regenerate(ctx, day)
		if err != nil {
			return fmt.Errorf("close diary: %w", err)
		}
		logger.Info("Diary closed", "reason", result.Reason, "messages", result.Messages)
		return nil
	}

	weekly, err := journal.NewWeekly(journal.WeeklyConfig{
		Prompts:     assembler,
		Completion:  model,
		Diary:       diary,
		Tasks:       tasks,
		Profiles:    profiles,
		Ticks:       ticks,
		Outbound:    delivery.Send,
		ProfilePath: cfg.profilePath,
		Location:    cfg.loc,
		Now:         time.Now,
		Logger:      logger,
	})
	if err != nil {
		return fmt.Errorf("build weekly reconciliation: %w", err)
	}

	runner, err := schedule.New(schedule.Config{
		Hourly:   hourly,
		Daily:    daily,
		Weekly:   weekly,
		Routines: routineService,
		Location: cfg.loc,
		Now:      time.Now,
		Logger:   logger,
	})
	if err != nil {
		return fmt.Errorf("build scheduler: %w", err)
	}

	// ── Channel ──────────────────────────────────────────────────────────────
	channelState, err := files.NewKV(cfg.channelPath)
	if err != nil {
		return err
	}

	wa, err := whatsapp.New(ctx, whatsapp.Config{
		DBPath:         cfg.waDBPath,
		AllowedNumbers: cfg.allowed,
		Store:          channelState,
		Transcribe:     model.Transcribe,
		Logger:         logger,
		// The channel is only usable once connected: the catch-up that may
		// need to send (weekly report) waits for it.
		OnReady: func(readyCtx context.Context) {
			result, err := runner.CatchUp(readyCtx)
			if err != nil {
				logger.Warn("Startup catch-up finished with errors", "err", err)
			}
			logger.Info("Catch-up done",
				"hourly", result.Hourly.Reason,
				"routines_sent", result.Routines.Sent,
				"daily", result.Daily.Reason)
		},
	})
	if err != nil {
		return fmt.Errorf("build whatsapp channel: %w", err)
	}

	delivery.attach(wa)

	wa.OnMessage(func(ctx context.Context, in whatsapp.Inbound) (string, error) {
		// Correlate every log line from this message with its WhatsApp id.
		ctx = agent.WithTrace(ctx, in.ID)
		// A reply closes the newest pending initiative before inference: the
		// user answered, even if the model then fails.
		if err := hourly.NoteReply(ctx, in.At); err != nil {
			logger.Warn("Could not close the answered initiative", "err", err)
		}
		// The harness delivers through Outbound, so the channel has nothing
		// left to send when this returns.
		if _, err := harness.Chat(ctx, in.Text); err != nil {
			return "", err
		}
		return "", nil
	})

	// ── Background clock ─────────────────────────────────────────────────────
	go tickLoop(ctx, runner, logger)

	logger.Info("Aria is up",
		"timezone", cfg.loc.String(),
		"database", cfg.dbPath)

	if err := wa.Run(ctx); err != nil {
		return fmt.Errorf("whatsapp: %w", err)
	}
	return nil
}

// sendOnce connects with the saved WhatsApp session, delivers one message to
// the persisted owner and disconnects. Only one client may hold a session at a
// time, so the running assistant must be stopped before this is used.
func sendOnce(ctx context.Context, logger *charm.Logger, cfg config, text string) error {
	state, err := files.NewKV(cfg.channelPath)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	result := make(chan error, 1)
	var wa *whatsapp.Client
	wa, err = whatsapp.New(ctx, whatsapp.Config{
		DBPath: cfg.waDBPath,
		Store:  state,
		Logger: logger,
		OnReady: func(readyCtx context.Context) {
			go func() {
				jid, ok := wa.AdminJID(readyCtx)
				if !ok {
					result <- fmt.Errorf("no owner JID persisted: the user never wrote")
					cancel()
					return
				}
				logger.Info("Sending one-off message", "jid", jid, "chars", len(text))
				result <- wa.SendText(readyCtx, jid, text)
				cancel()
			}()
		},
	})
	if err != nil {
		return fmt.Errorf("build whatsapp channel: %w", err)
	}

	runErr := wa.Run(ctx)

	select {
	case err := <-result:
		return err
	default:
		return runErr
	}
}

func tickLoop(ctx context.Context, runner *schedule.Runner, logger *charm.Logger) {
	ticker := time.NewTicker(tickEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := runner.Tick(ctx); err != nil {
				logger.Warn("Tick finished with errors", "err", err)
			}
		}
	}
}

type config struct {
	dbPath      string
	waDBPath    string
	channelPath string
	soulPath    string
	profilePath string

	apiKey  string
	baseURL string
	model   string
	groqKey string

	allowed []string
	loc     *time.Location
}

func loadConfig(logger *charm.Logger) (config, error) {
	cfg := config{
		dbPath:      getEnv("DATABASE_PATH", "./data/assistant.db"),
		waDBPath:    getEnv("WHATSAPP_DB_PATH", "./data/whatsapp.db"),
		channelPath: getEnv("CHANNEL_STATE_PATH", "./data/channel.json"),
		soulPath:    getEnv("SOUL_PATH", "./SOUL.md"),
		profilePath: getEnv("PROFILE_PATH", "./data/USER.md"),
		apiKey:      getEnv("OPENAI_API_KEY", ""),
		baseURL:     getEnv("OPENAI_BASE_URL", ""),
		model:       getEnv("OPENAI_MODEL", "gpt-4o-mini"),
		groqKey:     getEnv("GROQ_API_KEY", ""),
	}

	if cfg.apiKey == "" {
		return config{}, fmt.Errorf("OPENAI_API_KEY is required")
	}

	raw := getEnv("ALLOWED_NUMBERS", "")
	cfg.allowed = strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })

	loc, err := loadLocation(getEnv("TIMEZONE", ""))
	if err != nil {
		return config{}, err
	}
	cfg.loc = loc

	for _, path := range []string{cfg.dbPath, cfg.waDBPath, cfg.channelPath, cfg.profilePath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return config{}, fmt.Errorf("create directory for %s: %w", path, err)
		}
	}

	logger.Info("Configuration loaded",
		"model", cfg.model,
		"timezone", cfg.loc.String(),
		"allowed_numbers", len(cfg.allowed))

	return cfg, nil
}

// loadLocation resolves the single source of truth for time: TIMEZONE, or the
// host zone when unset. Every day boundary depends on it.
func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid TIMEZONE %q: %w", name, err)
	}
	return loc, nil
}

// seedProfile creates an empty, editable USER.md when it does not exist.
func seedProfile(path string) error {
	exists, err := files.Exists(path)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if err := files.SaveAtomic(path, ""); err != nil {
		return fmt.Errorf("seed profile: %w", err)
	}
	return nil
}

// loadOptional reads a file, treating absence as empty content.
func loadOptional(path string) (string, error) {
	exists, err := files.Exists(path)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	return files.Load(path)
}

// logProfileState surfaces the profile's real state at startup. An empty
// USER.md with promises of memory is exactly the failure this makes visible.
func logProfileState(ctx context.Context, store *profilestore.Store, versions domain.ProfileRepository, logger *charm.Logger) {
	current, err := store.Current(ctx)
	if err != nil {
		logger.Warn("Could not read profile state", "err", err)
		return
	}
	count, err := versions.Count(ctx)
	if err != nil {
		logger.Warn("Could not count profile versions", "err", err)
	}
	logger.Info("Profile state", "path", store.Path(), "bytes", len(current), "versions", count)
}

func newLogger(level string) *charm.Logger {
	parsed, err := charm.ParseLevel(level)
	if err != nil {
		parsed = charm.InfoLevel
	}
	return charm.NewWithOptions(os.Stderr, charm.Options{
		ReportCaller: parsed >= charm.DebugLevel,
		Level:        parsed,
	})
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
