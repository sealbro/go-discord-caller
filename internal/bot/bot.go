package bot

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave/golibdave"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/config"
	"github.com/sealbro/go-discord-caller/internal/dave"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"github.com/sealbro/go-discord-caller/internal/opus"
	"github.com/sealbro/go-discord-caller/internal/pool"
	"github.com/sealbro/go-discord-caller/internal/store"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/metric"
)

// SessionManager handles voice raid session lifecycle.
type SessionManager interface {
	StartVoiceRaid(ctx context.Context, guildID snowflake.ID, cancelFunc context.CancelFunc, mode guild.RaidMode, opts ...manager.StartOption) (ally.Code, error)
	// CheckDeafenReadiness reports whether the owner bot can server-deafen the
	// guild's speakers. A missing permission refuses the start; an outranking
	// speaker is surfaced in the /start reply rather than only the logs.
	CheckDeafenReadiness(guildID snowflake.ID) manager.DeafenReadiness
	StopVoiceRaid(ctx context.Context, guildID snowflake.ID) error
	JoinSession(ctx context.Context, guestGuildID snowflake.ID, cancelFunc context.CancelFunc, mode guild.RaidMode, code ally.Code, opts ...manager.StartOption) (guild.RaidMode, error)
	HasActiveSession(guildID snowflake.ID) bool
	SetupLocked(guildID snowflake.ID) bool
	AutoRoute(guildID, channelID snowflake.ID)
	CheckGuildChannelAccess(guildID snowflake.ID) []manager.ChannelAccessWarning
	SpeakersWithMissingChannel(guildID snowflake.ID) []manager.ChannelAccessWarning
	EnsureGuildReady(guildID snowflake.ID)
	ReconnectBotChannel(ctx context.Context, guildID, botUserID snowflake.ID, reason manager.RejoinReason)
	OnBotVoiceMove(ctx context.Context, guildID, botUserID snowflake.ID, currentChannelID *snowflake.ID)
	NotifyMemberUpdate(guildID snowflake.ID, member discord.Member)
	RefreshVoiceView(guildID snowflake.ID)
	// SetPriorityMode switches priority mode for the running raid only; false
	// when no raid is running.
	SetPriorityMode(guildID snowflake.ID, on bool) bool
	// CaptureRoleWithoutPriority returns the capture role when the running raid
	// is in priority mode and the role lacks Priority Speaker.
	CaptureRoleWithoutPriority(guildID snowflake.ID) (snowflake.ID, bool)
	// PriorityMode reports whether the running raid is in priority mode.
	PriorityMode(guildID snowflake.ID) bool
	// ClearPriority forgets that a user holds the priority key.
	ClearPriority(guildID, userID snowflake.ID)
	// SetCallerMuted mutes or unmutes a caller for the running raid only;
	// false when no raid is running.
	SetCallerMuted(guildID, userID snowflake.ID, muted bool) bool
}

// BindingManager handles channel and role bindings.
type BindingManager interface {
	BindRole(guildID snowflake.ID, roleType store.RoleType, roleID snowflake.ID)
	UnbindRole(guildID snowflake.ID, roleType store.RoleType)
	BindChannel(guildID, userID, channelID snowflake.ID) error
	UnbindChannel(guildID, userID snowflake.ID)
	GetBoundChannel(guildID, userID snowflake.ID) (snowflake.ID, bool)
	ChannelDeleted(guildID, channelID snowflake.ID)
	RoleDeleted(guildID, roleID snowflake.ID)
	PruneDeletedRoles(guildID snowflake.ID)
	OwnerBotID() snowflake.ID
	BindLocale(guildID snowflake.ID, locale string)
	UnbindLocale(guildID snowflake.ID)
	GetLocale(guildID snowflake.ID) string
	// SetPriorityModeDefault saves whether raids start in priority mode when
	// /start does not say.
	SetPriorityModeDefault(guildID snowflake.ID, on bool)
	PriorityModeDefault(guildID snowflake.ID) bool
	SessionIdleTimeout() time.Duration
	// SetDefaultMode saves the /start mode choice used when /start names none;
	// "" clears it. DefaultMode returns it, or "" if none is set.
	SetDefaultMode(guildID snowflake.ID, mode string)
	DefaultMode(guildID snowflake.ID) string
	ResetAllyCode(guildID snowflake.ID) string
}

// SpeakerManager handles speaker registration and configuration.
type SpeakerManager interface {
	ToggleSpeaker(guildID, speakerID snowflake.ID, enabled bool) error
	NextSpeakerID(guildID snowflake.ID) (snowflake.ID, bool)
	HasAvailableToken(guildID snowflake.ID) bool
}

// StatusProvider provides read-only status and authorization queries.
type StatusProvider interface {
	GetStatus(guildID snowflake.ID) guild.Status
	HasManagerRole(guildID snowflake.ID, memberRoleIDs []snowflake.ID) bool
	HasCallerRole(guildID snowflake.ID, memberRoleIDs []snowflake.ID) bool
	IsBot(user discord.User) bool
	// ViewerVoice reports where a member is in voice relative to the raid.
	ViewerVoice(guildID, userID snowflake.ID) manager.ViewerVoice
	// RaidCallers lists the raid's callers; false when no raid is running.
	RaidCallers(guildID snowflake.ID) (manager.RaidCallers, bool)
	// SuggestPriority reports whether the raid has enough callers for its bots
	// that priority mode would help, while it is off and no manager chose it.
	SuggestPriority(guildID snowflake.ID) (manager.PrioritySuggestion, bool)
	// CallerRoleTooBroad reports the raid's relayed channel where the largest
	// share of members hold the caller role, when that share is most of them.
	CallerRoleTooBroad(guildID snowflake.ID) (manager.CallerRoleBreadth, bool)
}

// SeedManager handles speaker bot registration on startup and guild events.
type SeedManager interface {
	SeedExistingSpeakers(guildIDs []snowflake.ID)
	TrySeedMember(guildID, newUserID snowflake.ID)
	RemoveSpeaker(guildID, userID snowflake.ID)
	ForgetGuild(ctx context.Context, guildID snowflake.ID)
}

// LifecycleManager handles startup hooks and graceful shutdown.
type LifecycleManager interface {
	StartMetrics()
	Shutdown(ctx context.Context)
}

// ManagerService is the full interface consumed by the bot layer.
// It composes focused sub-interfaces for better separation of concerns.
type ManagerService interface {
	SessionManager
	BindingManager
	SpeakerManager
	StatusProvider
	SeedManager
	LifecycleManager
}

// Bot wraps the disgo client and all application services.
type Bot struct {
	client        *bot.Client
	manager       ManagerService
	store         store.Store
	poolSvc       *pool.Service
	speakerTokens []string
	guildReadyCh  chan []snowflake.ID
	bundle        *i18n.Bundle
	daveStats     *dave.Stats
	daveMetrics   *telemetry.DaveMetrics

	shutdownTimeout time.Duration // zero means defaultShutdownTimeout
}

// New creates and configures a new Bot instance. It performs no network I/O —
// all connections are established in Run.
// st is the persistent store; callers are responsible for creating it
// (e.g. store.NewYAMLStore for production, store.NewInMemoryStore for tests).
func New(cfg *config.Config, st store.Store, meter metric.Meter) (*Bot, error) {
	// Command router
	r := handler.New()

	// Buffered channel (cap 1) receives guild IDs from the Ready event for command sync.
	guildReadyCh := make(chan []snowflake.ID, 1)

	// Shared by the owner client and the speaker pool. Created here because the
	// clients are built before the meter exists; StartMetrics attaches it later.
	daveStats := dave.NewStats()
	// Same reason: the manager that acts on a stall is built after the clients.
	daveStalls := dave.NewEncryptStalls()

	// Manager (owner) bot client — production adds the command router.
	client, err := NewOwnerClient(cfg.OwnerBotToken, daveStats, daveStalls,
		bot.WithGatewayConfigOpts(gateway.WithIntents(
			gateway.IntentGuilds,
			gateway.IntentGuildMembers,
			gateway.IntentGuildVoiceStates,
		)),
		bot.WithEventListeners(r),
	)
	if err != nil {
		return nil, err
	}

	// Capture guild IDs from the Ready event for use in command sync.
	client.AddEventListeners(bot.NewListenerFunc(func(e *events.Ready) {
		ids := make([]snowflake.ID, 0, len(e.Guilds))
		for _, g := range e.Guilds {
			ids = append(ids, g.ID)
		}
		select {
		case guildReadyCh <- ids:
		default:
		}
	}))

	ownerBotID, ok := guild.BotUserID(cfg.OwnerBotToken)
	if !ok {
		return nil, fmt.Errorf("failed to get owner bot ID from token")
	}

	// Metrics — must be created after telemetry.Setup so the OTel SDK is initialised.
	metrics, err := telemetry.NewMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("failed to init metrics: %w", err)
	}
	metrics.SetCounterTail(cfg.MetricsCounterTail)

	// Registered here rather than in NewOwnerClient because the metrics are
	// built after the client — same reason as the Ready listener above.
	client.AddEventListeners(pool.VoiceRegionListeners(ownerBotID, &metrics.Voice)...)
	metrics.Pool.SeedGatewayReady(context.Background(), ownerBotID)
	client.AddEventListeners(bot.NewListenerFunc(func(*events.Ready) {
		metrics.Pool.GatewayReady(context.Background(), ownerBotID)
	}))

	poolSvc := pool.NewService(&metrics.Pool, &metrics.Voice, daveStats, daveStalls)
	poolSvc.RegisterBot(ownerBotID, "", client)
	managerSvc := manager.NewService(st, poolSvc, client, ownerBotID, cfg.Test, metrics)
	daveStalls.SetHandler(managerSvc.OnEncryptStall)
	poolSvc.SetFreshGatewayHandler(managerSvc.OnSpeakerFreshGateway)
	managerSvc.SetSessionIdleTimeout(cfg.SessionIdleTimeout)
	managerSvc.SetMixerMaxBitrate(cfg.MixerMaxBitrate)
	if cfg.MixerChannels != 0 {
		if err := opus.SetChannels(cfg.MixerChannels); err != nil {
			return nil, fmt.Errorf("mixer channels: %w", err)
		}
	}
	if err := opus.SetEncoderSettings(MixerEncoderSettings(cfg)); err != nil {
		return nil, fmt.Errorf("mixer encoder: %w", err)
	}
	encoder := opus.CurrentEncoderSettings()
	slog.Info("mixer settings", slog.Int("channels", opus.Channels()), slog.Int("complexity", encoder.Complexity),
		slog.Bool("fec", encoder.FEC), slog.Int("expected_loss", encoder.ExpectedLoss()))

	bundle, err := i18n.NewBundle()
	if err != nil {
		return nil, fmt.Errorf("failed to load i18n bundle: %w", err)
	}
	slog.Info("i18n bundle loaded", slog.Int("locales", len(bundle.Tags())))

	// Wire command handlers.
	cmdHandlers := NewCommandHandlers(managerSvc, &metrics.Bot, bundle)
	cmdHandlers.SetAboutURL(cfg.AboutURL)
	cmdHandlers.Register(r)

	b := &Bot{
		client:        client,
		daveStats:     daveStats,
		daveMetrics:   &metrics.Dave,
		manager:       managerSvc,
		store:         st,
		poolSvc:       poolSvc,
		speakerTokens: cfg.SpeakerTokens,
		guildReadyCh:  guildReadyCh,
		bundle:        bundle,
	}

	// Built before the listeners are attached so onGuildJoin can call back into
	// b.syncGuildCommands. No network I/O happens here — the gateway opens in Run.
	client.AddEventListeners(EventListeners(managerSvc, b.syncGuildCommands, cmdHandlers.SpeakerJoined)...)

	return b, nil
}

// Run connects the speaker pool, opens the owner gateway, registers slash commands,
// and blocks until ctx is cancelled.
func (b *Bot) Run(ctx context.Context) error {
	if err := connectPool(ctx, b.poolSvc, b.speakerTokens); err != nil {
		return err
	}
	b.poolSvc.StartWatchdog(ctx, 30*time.Second)
	b.poolSvc.StartMetrics()
	b.daveStats.StartMetrics(b.daveMetrics)
	b.manager.StartMetrics()

	if err := b.client.OpenGateway(ctx); err != nil {
		return err
	}
	defer b.shutdown()

	// Wait for the Ready event to deliver guild IDs, then sync slash commands.
	var guildIDs []snowflake.ID
	select {
	case guildIDs = <-b.guildReadyCh:
	case <-time.After(10 * time.Second):
		slog.WarnContext(ctx, "timed out waiting for Ready event, skipping command sync")
	}
	b.syncCommands(ctx, guildIDs)

	if selfUser, ok := b.client.Caches.SelfUser(); ok {
		slog.InfoContext(ctx, "owner bot invite URL",
			slog.String("url", installOwnerURL(selfUser.ID)),
		)
	}
	b.poolSvc.StartVerificationPoll(ctx, time.Hour)

	slog.InfoContext(ctx, "bot is running. Press Ctrl+C to stop.")

	<-ctx.Done()

	slog.Info("shutting down...")

	return nil
}

// syncCommands registers the owner bot's slash commands globally — the app
// directory's "Popular Slash Commands" lists only global commands — and empties
// every guild's own set. Guild copies from builds that registered per guild
// would otherwise show each command twice in that guild.
func (b *Bot) syncCommands(ctx context.Context, guildIDs []snowflake.ID) {
	commands := BuildCommands(b.bundle)
	if _, err := b.client.Rest.SetGlobalCommands(b.client.ApplicationID, commands); err != nil {
		slog.ErrorContext(ctx, "failed to sync global commands", slog.Any("err", err))
	} else {
		names := make([]string, 0, len(commands))
		for _, c := range commands {
			names = append(names, c.CommandName())
		}
		slices.Sort(names)
		slog.InfoContext(ctx, "synced global commands", slog.String("commands", strings.Join(names, ", ")))
	}

	for _, gid := range guildIDs {
		b.syncGuildCommands(ctx, gid)
	}
}

// syncGuildCommands empties one guild's own command set. A guild joined while
// running already sees the global commands; this only matters for a guild that
// removed the bot while commands were registered per guild, whose copies
// outlive the bot's membership.
func (b *Bot) syncGuildCommands(ctx context.Context, guildID snowflake.ID) {
	if _, err := b.client.Rest.SetGuildCommands(b.client.ApplicationID, guildID, nil); err != nil {
		slog.ErrorContext(ctx, "failed to clear guild commands",
			slog.String("guild_id", guildID.String()),
			slog.Any("err", err),
		)
	}
}

// NewOwnerClient builds a disgo client for the owner (manager) bot.
// Base config covers DAVE E2EE voice and the owner cache. Callers supply
// their own intents and any extra options (e.g. event listeners, extra intents).
// daveStats counts decrypt outcomes per sending user; pass the same one given
// to the speaker pool so owner and speakers report into a single series.
// daveStalls receives the bot's stalled-encryptor reports.
func NewOwnerClient(token string, daveStats *dave.Stats, daveStalls *dave.EncryptStalls, opts ...bot.ConfigOpt) (*bot.Client, error) {
	botUserID, _ := guild.BotUserID(token)

	var caches cache.Caches
	base := []bot.ConfigOpt{
		bot.WithCacheConfigOpts(ownerCacheOpts(&caches)...),
		bot.WithEventListeners(ownerCacheListeners()...),
		bot.WithEventListeners(pool.VoiceJoinTraceListeners(botUserID)...),
		ownerGatewayHandlers(),
		pool.IdentifyBackoffOpt(botUserID),
		bot.WithVoiceManagerConfigOpts(
			voice.WithDaveSessionCreateFunc(dave.Instrument(golibdave.NewSession, daveStats, daveStalls.Option())),
			pool.AudioSenderOpt(),
			pool.VoiceConnOpt(),
			voice.WithLogger(telemetry.VoiceLogger(botUserID)),
		),
	}
	client, err := disgo.New(token, append(base, opts...)...)
	if err != nil {
		return nil, err
	}
	pool.GuardVoiceManagerClose(client)
	caches = client.Caches
	return client, nil
}

// connectPool opens one gateway per speaker token and fails if any are not connected.
func connectPool(ctx context.Context, poolSvc *pool.Service, tokens []string) error {
	poolCtx, poolCancel := context.WithTimeout(ctx, 30*time.Second)
	poolSvc.ConnectPool(poolCtx, tokens)
	poolCancel()

	total := len(poolSvc.GetIDs())
	connected := len(poolSvc.GetClients())
	if connected < total {
		return fmt.Errorf("speaker pool: only %d/%d speaker gateways connected at startup", connected, total)
	}
	slog.InfoContext(ctx, "speaker pool ready", slog.Int("total", total))
	return nil
}

// defaultShutdownTimeout keeps shutdown under the 30 s an orchestrator usually
// waits before killing the process, so the store is always closed. disgo's REST
// Close waits for every request in flight.
const defaultShutdownTimeout = 25 * time.Second

// shutdown stops all raids, closes all speaker gateways, then the owner
// gateway, and finally the store.
func (b *Bot) shutdown() {
	timeout := b.shutdownTimeout
	if timeout == 0 {
		timeout = defaultShutdownTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	b.manager.Shutdown(ctx)
	b.client.Close(ctx)
	b.store.Close()
}

// MixerEncoderSettings applies MIXER_COMPLEXITY and MIXER_FEC to the built-in
// encoder defaults.
func MixerEncoderSettings(cfg *config.Config) opus.EncoderSettings {
	s := opus.DefaultEncoderSettings
	if cfg.MixerComplexity >= 0 {
		s.Complexity = cfg.MixerComplexity
	}
	s.FEC = !cfg.MixerFECOff
	return s
}
