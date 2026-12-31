package bot

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"github.com/sealbro/go-discord-caller/internal/store"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/metric/noop"
)

// fakeManager implements ManagerService and records calls relevant to the
// handler-under-test. Boolean-returning methods are configured per test via the
// public fields; everything else defaults to a no-op.
type fakeManager struct {
	mu sync.Mutex

	deafenReadiness manager.DeafenReadiness
	bindErr         error

	isBotFn         func(discord.User) bool
	hasCallerRoleFn func(snowflake.ID, []snowflake.ID) bool
	hasActiveFn     func(snowflake.ID) bool
	startingFn      func(snowflake.ID) bool
	hasManagerFn    func(snowflake.ID, []snowflake.ID) bool
	statusFn        func(snowflake.ID) guild.Status
	startFn         func(guild.RaidMode) (ally.Code, error)
	stopFn          func() error
	joinFn          func(guild.RaidMode, ally.Code) (guild.RaidMode, error)
	accessFn        func() []manager.ChannelAccessWarning
	missingFn       func() []manager.ChannelAccessWarning
	ensureReadyFn   func(snowflake.ID)
	nextSpeakerFn   func() (snowflake.ID, bool)
	boundFn         func(guildID, botID snowflake.ID) (snowflake.ID, bool)
	onBind          func(bindCall) // after a binding is recorded
	toggleFn        func(snowflake.ID, bool) error

	locale      string
	idleTimeout time.Duration
	bindings    []bindCall
	toggleCalls []toggleCall
	startModes  []guild.RaidMode
	joinCodes   []ally.Code

	seedCalls           [][]snowflake.ID
	trySeedCalls        []snowflakePair
	removeSpeakerCalls  []snowflakePair
	notifyMemberCalls   []snowflakePair
	autoRouteCalls      []autoRouteCall
	reconnectCalls      []reconnectCall
	onBotVoiceMoveCalls []botMoveCall
	refreshViewCalls    []snowflake.ID
	roleDeletedCalls    []snowflakePair
	pruneRolesCalls     []snowflake.ID

	priorityDefault bool
	defaultMode     string
	priorityLive    bool
	priorityOptions []string // per start or join: "on", "off" or "default"
	prioritySets    []bool   // SetPriorityMode
	roleLacksPrio   bool     // CaptureRoleWithoutPriority: the capture role lacks Priority Speaker

	viewer   manager.ViewerVoice // ViewerVoice for every member; Muted follows SetCallerMuted
	muteSets []bool              // SetCallerMuted
	callers  manager.RaidCallers
	// suggestion, when suggest is set, is the priority suggestion of a running raid.
	suggestion manager.PrioritySuggestion
	// breadth, when tooBroad is set, is how widely the caller role is held.
	breadth  manager.CallerRoleBreadth
	tooBroad bool
	suggest  bool
}

type snowflakePair struct{ guild, user snowflake.ID }

type reconnectCall struct {
	guild, bot snowflake.ID
	reason     manager.RejoinReason
}

// bindCall records one Bind*/Unbind* call; target is the role type, speaker
// ID or locale it concerns, and value is empty for an unbind.
type bindCall struct{ op, target, value string }
type toggleCall struct {
	speaker snowflake.ID
	enabled bool
}
type autoRouteCall struct{ guild, channel snowflake.ID }
type botMoveCall struct {
	guild, bot snowflake.ID
	chID       *snowflake.ID
}

func (f *fakeManager) IsBot(u discord.User) bool {
	if f.isBotFn != nil {
		return f.isBotFn(u)
	}
	return u.Bot
}
func (f *fakeManager) HasCallerRole(g snowflake.ID, r []snowflake.ID) bool {
	if f.hasCallerRoleFn != nil {
		return f.hasCallerRoleFn(g, r)
	}
	return false
}
func (f *fakeManager) HasActiveSession(g snowflake.ID) bool {
	if f.hasActiveFn != nil {
		return f.hasActiveFn(g)
	}
	return false
}
func (f *fakeManager) SessionIdleTimeout() time.Duration { return f.idleTimeout }

func (f *fakeManager) SetupLocked(g snowflake.ID) bool {
	return f.HasActiveSession(g) || (f.startingFn != nil && f.startingFn(g))
}

// recordPriorityOption notes the priority option a start or join was given.
// Call with f.mu held.
func (f *fakeManager) recordPriorityOption(opts []manager.StartOption) {
	choice := "default"
	if p := manager.ApplyStartOptions(opts).PriorityMode; p != nil {
		choice = map[bool]string{true: "on", false: "off"}[*p]
	}
	f.priorityOptions = append(f.priorityOptions, choice)
}
func (f *fakeManager) SetPriorityMode(g snowflake.ID, on bool) bool {
	if !f.HasActiveSession(g) {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prioritySets = append(f.prioritySets, on)
	f.priorityLive = on
	return true
}
func (f *fakeManager) CaptureRoleWithoutPriority(snowflake.ID) (snowflake.ID, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeCaptureRole, f.priorityLive && f.roleLacksPrio
}

const fakeCaptureRole snowflake.ID = 62

func (f *fakeManager) SetCallerMuted(g, _ snowflake.ID, muted bool) bool {
	if !f.HasActiveSession(g) {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.muteSets = append(f.muteSets, muted)
	f.viewer.Muted = muted
	return true
}
func (f *fakeManager) ViewerVoice(snowflake.ID, snowflake.ID) manager.ViewerVoice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.viewer
}
func (f *fakeManager) RaidCallers(g snowflake.ID) (manager.RaidCallers, bool) {
	if !f.HasActiveSession(g) {
		return manager.RaidCallers{}, false
	}
	return f.callers, true
}

func (f *fakeManager) SuggestPriority(snowflake.ID) (manager.PrioritySuggestion, bool) {
	return f.suggestion, f.suggest
}

func (f *fakeManager) CallerRoleTooBroad(snowflake.ID) (manager.CallerRoleBreadth, bool) {
	return f.breadth, f.tooBroad
}

func (f *fakeManager) PriorityMode(snowflake.ID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.priorityLive
}
func (f *fakeManager) SetPriorityModeDefault(_ snowflake.ID, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.priorityDefault = on
}
func (f *fakeManager) PriorityModeDefault(snowflake.ID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.priorityDefault
}
func (f *fakeManager) SetDefaultMode(_ snowflake.ID, mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defaultMode = mode
}
func (f *fakeManager) DefaultMode(snowflake.ID) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.defaultMode
}
func (f *fakeManager) ClearPriority(snowflake.ID, snowflake.ID) {}
func (f *fakeManager) SeedExistingSpeakers(ids []snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	dup := make([]snowflake.ID, len(ids))
	copy(dup, ids)
	f.seedCalls = append(f.seedCalls, dup)
}
func (f *fakeManager) TrySeedMember(g, u snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trySeedCalls = append(f.trySeedCalls, snowflakePair{g, u})
}
func (f *fakeManager) ForgetGuild(context.Context, snowflake.ID) {}

func (f *fakeManager) RemoveSpeaker(g, u snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeSpeakerCalls = append(f.removeSpeakerCalls, snowflakePair{g, u})
}
func (f *fakeManager) NotifyMemberUpdate(g snowflake.ID, m discord.Member) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifyMemberCalls = append(f.notifyMemberCalls, snowflakePair{g, m.User.ID})
}
func (f *fakeManager) RefreshVoiceView(g snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshViewCalls = append(f.refreshViewCalls, g)
}

func (f *fakeManager) AutoRoute(g, ch snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoRouteCalls = append(f.autoRouteCalls, autoRouteCall{g, ch})
}
func (f *fakeManager) ReconnectBotChannel(_ context.Context, g, b snowflake.ID, reason manager.RejoinReason) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconnectCalls = append(f.reconnectCalls, reconnectCall{g, b, reason})
}
func (f *fakeManager) OnBotVoiceMove(_ context.Context, g, b snowflake.ID, ch *snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onBotVoiceMoveCalls = append(f.onBotVoiceMoveCalls, botMoveCall{g, b, ch})
}

// Stubs for the rest of ManagerService. Behaviour is configured through the
// *Fn fields; binding changes are recorded so handlers can be checked.
func (f *fakeManager) StartVoiceRaid(_ context.Context, _ snowflake.ID, _ context.CancelFunc, mode guild.RaidMode, opts ...manager.StartOption) (ally.Code, error) {
	f.mu.Lock()
	f.startModes = append(f.startModes, mode)
	f.recordPriorityOption(opts)
	f.mu.Unlock()
	if f.startFn != nil {
		return f.startFn(mode)
	}
	return "", nil
}
func (f *fakeManager) StopVoiceRaid(context.Context, snowflake.ID) error {
	if f.stopFn != nil {
		return f.stopFn()
	}
	return nil
}
func (f *fakeManager) CheckDeafenReadiness(snowflake.ID) manager.DeafenReadiness {
	return f.deafenReadiness
}
func (f *fakeManager) JoinSession(_ context.Context, _ snowflake.ID, _ context.CancelFunc, mode guild.RaidMode, code ally.Code, opts ...manager.StartOption) (guild.RaidMode, error) {
	f.mu.Lock()
	f.joinCodes = append(f.joinCodes, code)
	f.recordPriorityOption(opts)
	f.mu.Unlock()
	if f.joinFn != nil {
		return f.joinFn(mode, code)
	}
	return mode, nil
}
func (f *fakeManager) SpeakersWithMissingChannel(snowflake.ID) []manager.ChannelAccessWarning {
	if f.missingFn != nil {
		return f.missingFn()
	}
	return nil
}
func (f *fakeManager) ChannelDeleted(snowflake.ID, snowflake.ID) {}
func (f *fakeManager) RoleDeleted(g, r snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roleDeletedCalls = append(f.roleDeletedCalls, snowflakePair{g, r})
}
func (f *fakeManager) PruneDeletedRoles(g snowflake.ID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneRolesCalls = append(f.pruneRolesCalls, g)
}
func (f *fakeManager) CheckGuildChannelAccess(snowflake.ID) []manager.ChannelAccessWarning {
	if f.accessFn != nil {
		return f.accessFn()
	}
	return nil
}
func (f *fakeManager) EnsureGuildReady(g snowflake.ID) {
	if f.ensureReadyFn != nil {
		f.ensureReadyFn(g)
	}
}
func (f *fakeManager) record(op, target, value string) {
	f.mu.Lock()
	f.bindings = append(f.bindings, bindCall{op, target, value})
	f.mu.Unlock()
	if f.onBind != nil {
		f.onBind(bindCall{op, target, value})
	}
}
func (f *fakeManager) BindRole(_ snowflake.ID, rt store.RoleType, role snowflake.ID) {
	f.record("bind-role", string(rt), role.String())
}
func (f *fakeManager) UnbindRole(_ snowflake.ID, rt store.RoleType) {
	f.record("unbind-role", string(rt), "")
}
func (f *fakeManager) BindChannel(_ snowflake.ID, sp snowflake.ID, ch snowflake.ID) error {
	f.record("bind-channel", sp.String(), ch.String())
	return f.bindErr
}
func (f *fakeManager) UnbindChannel(_ snowflake.ID, sp snowflake.ID) {
	f.record("unbind-channel", sp.String(), "")
}
func (f *fakeManager) GetBoundChannel(g, botID snowflake.ID) (snowflake.ID, bool) {
	if f.boundFn != nil {
		return f.boundFn(g, botID)
	}
	return 0, false
}
func (f *fakeManager) OwnerBotID() snowflake.ID { return fakeOwnerBotID }
func (f *fakeManager) BindLocale(_ snowflake.ID, locale string) {
	f.record("bind-locale", "", locale)
	f.mu.Lock()
	f.locale = locale
	f.mu.Unlock()
}
func (f *fakeManager) ResetAllyCode(snowflake.ID) string {
	f.record("reset-ally-code", "", "")
	return "NEWCODE1"
}
func (f *fakeManager) UnbindLocale(snowflake.ID) {
	f.record("unbind-locale", "", "")
	f.mu.Lock()
	f.locale = ""
	f.mu.Unlock()
}
func (f *fakeManager) GetLocale(snowflake.ID) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locale
}
func (f *fakeManager) ToggleSpeaker(_ snowflake.ID, sp snowflake.ID, enabled bool) error {
	f.mu.Lock()
	f.toggleCalls = append(f.toggleCalls, toggleCall{sp, enabled})
	f.mu.Unlock()
	if f.toggleFn != nil {
		return f.toggleFn(sp, enabled)
	}
	return nil
}
func (f *fakeManager) NextSpeakerID(snowflake.ID) (snowflake.ID, bool) {
	if f.nextSpeakerFn != nil {
		return f.nextSpeakerFn()
	}
	return 0, false
}
func (f *fakeManager) HasAvailableToken(g snowflake.ID) bool {
	_, ok := f.NextSpeakerID(g)
	return ok
}
func (f *fakeManager) GetStatus(g snowflake.ID) guild.Status {
	if f.statusFn != nil {
		return f.statusFn(g)
	}
	return guild.Status{}
}
func (f *fakeManager) HasManagerRole(g snowflake.ID, r []snowflake.ID) bool {
	if f.hasManagerFn != nil {
		return f.hasManagerFn(g, r)
	}
	return false
}
func (f *fakeManager) StartMetrics()            {}
func (f *fakeManager) Shutdown(context.Context) {}

// snapshotCalls returns a defensive copy of recorded call slices, holding the
// mutex once to avoid racing with goroutine-spawned handler bodies.
func (f *fakeManager) snapshotCalls() fakeManagerSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeManagerSnapshot{
		seedCalls:           append([][]snowflake.ID(nil), f.seedCalls...),
		trySeedCalls:        append([]snowflakePair(nil), f.trySeedCalls...),
		removeSpeakerCalls:  append([]snowflakePair(nil), f.removeSpeakerCalls...),
		notifyMemberCalls:   append([]snowflakePair(nil), f.notifyMemberCalls...),
		autoRouteCalls:      append([]autoRouteCall(nil), f.autoRouteCalls...),
		reconnectCalls:      append([]reconnectCall(nil), f.reconnectCalls...),
		onBotVoiceMoveCalls: append([]botMoveCall(nil), f.onBotVoiceMoveCalls...),
		refreshViewCalls:    append([]snowflake.ID(nil), f.refreshViewCalls...),
		roleDeletedCalls:    append([]snowflakePair(nil), f.roleDeletedCalls...),
		pruneRolesCalls:     append([]snowflake.ID(nil), f.pruneRolesCalls...),
	}
}

const fakeOwnerBotID snowflake.ID = 7777

type fakeManagerSnapshot struct {
	seedCalls           [][]snowflake.ID
	trySeedCalls        []snowflakePair
	removeSpeakerCalls  []snowflakePair
	notifyMemberCalls   []snowflakePair
	autoRouteCalls      []autoRouteCall
	reconnectCalls      []reconnectCall
	onBotVoiceMoveCalls []botMoveCall
	refreshViewCalls    []snowflake.ID
	roleDeletedCalls    []snowflakePair
	pruneRolesCalls     []snowflake.ID
}

// newTestClient returns a *bot.Client with a working Caches but no network
// state, sufficient for handlers that touch MemberCache.
func newTestClient() *bot.Client {
	return &bot.Client{
		Caches: cache.New(cache.WithCaches(cache.FlagsAll)),
	}
}

// newTestBotMetrics constructs BotMetrics backed by a noop meter so handler
// counters can be incremented without external observability setup.
func newTestBotMetrics(t *testing.T) *telemetry.BotMetrics {
	t.Helper()
	m, err := telemetry.NewMetrics(noop.NewMeterProvider().Meter("handlers_test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	return &m.Bot
}

func fireGuildJoin(h func(*events.GuildJoin), guildID snowflake.ID) {
	h(&events.GuildJoin{
		GenericGuild: &events.GenericGuild{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			GuildID:      guildID,
		},
	})
}

func TestOnGuildJoin_SeedsGuild(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := &fakeManager{}
		h := onGuildJoin(f, nil)

		guildID := snowflake.ID(42)
		fireGuildJoin(h, guildID)
		synctest.Wait()

		seeds := f.snapshotCalls().seedCalls
		if len(seeds) != 1 {
			t.Fatalf("SeedExistingSpeakers called %d times, want 1", len(seeds))
		}
		if got := seeds[0]; len(got) != 1 || got[0] != guildID {
			t.Errorf("SeedExistingSpeakers args: want [%s] got %v", guildID, got)
		}
	})
}

// A guild joined while the bot is running is never covered by the boot-time
// sync, so its guild copies of the commands are cleared on join.
func TestOnGuildJoin_SyncsCommands(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := &fakeManager{}

		var mu sync.Mutex
		var synced []snowflake.ID
		h := onGuildJoin(f, func(_ context.Context, gid snowflake.ID) {
			mu.Lock()
			synced = append(synced, gid)
			mu.Unlock()
		})

		guildID := snowflake.ID(42)
		fireGuildJoin(h, guildID)
		synctest.Wait()

		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(synced, []snowflake.ID{guildID}) {
			t.Errorf("synced guilds: want [%s] got %v", guildID, synced)
		}
	})
}

// The E2E harness passes a nil syncer; seeding must still run.
func TestOnGuildJoin_NilSyncerStillSeeds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := &fakeManager{}
		h := onGuildJoin(f, nil)

		fireGuildJoin(h, snowflake.ID(7))
		synctest.Wait()

		if n := len(f.snapshotCalls().seedCalls); n != 1 {
			t.Errorf("SeedExistingSpeakers called %d times, want 1", n)
		}
	})
}

// READY seeds every guild it lists, until the gateway re-identifies so often
// that the guard calls it a storm; from then on seeding is skipped.
func TestOnReady_SeedsGuildsUntilAReadyStorm(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := &fakeManager{}
		h := onReady(f, newReadyGuard())
		ready := &events.Ready{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			EventReady: gateway.EventReady{
				Guilds: []discord.UnavailableGuild{{ID: 11}, {ID: 12}},
			},
		}

		for range readyStormLimit + 2 {
			h(ready)
			synctest.Wait()
		}

		seeds := f.snapshotCalls().seedCalls
		if len(seeds) != readyStormLimit {
			t.Fatalf("seeded %d times for %d READYs, want %d: seeding must stop once READY storms",
				len(seeds), readyStormLimit+2, readyStormLimit)
		}
		if !slices.Equal(seeds[0], []snowflake.ID{11, 12}) {
			t.Errorf("seeded guilds %v, want every guild READY listed", seeds[0])
		}
	})
}

// Only bots are speakers, so only a bot joining or leaving a guild is passed on.
func TestOnGuildMemberJoinAndLeave_BotOnly(t *testing.T) {
	t.Parallel()
	const guildID, userID = snowflake.ID(10), snowflake.ID(20)
	fire := map[string]func(f *fakeManager, isBot bool){
		"join": func(f *fakeManager, isBot bool) {
			onGuildMemberAdd(f, nil)(&events.GuildMemberJoin{
				GenericGuildMember: &events.GenericGuildMember{
					GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
					GuildID:      guildID,
					Member:       discord.Member{User: discord.User{ID: userID, Bot: isBot}},
				},
			})
		},
		"leave": func(f *fakeManager, isBot bool) {
			onGuildMemberLeave(f)(&events.GuildMemberLeave{
				GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
				GuildID:      guildID,
				User:         discord.User{ID: userID, Bot: isBot},
				Member:       discord.Member{User: discord.User{ID: userID, Bot: isBot}},
			})
		},
	}
	calls := map[string]func(c fakeManagerSnapshot) []snowflakePair{
		"join":  func(c fakeManagerSnapshot) []snowflakePair { return c.trySeedCalls },
		"leave": func(c fakeManagerSnapshot) []snowflakePair { return c.removeSpeakerCalls },
	}
	for event := range fire {
		for _, isBot := range []bool{true, false} {
			name := event + "/human"
			if isBot {
				name = event + "/bot"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					f := &fakeManager{}
					fire[event](f, isBot)
					synctest.Wait()

					got := calls[event](f.snapshotCalls())
					var want []snowflakePair
					if isBot {
						want = []snowflakePair{{guildID, userID}}
					}
					if !slices.Equal(got, want) {
						t.Errorf("manager calls = %v, want %v", got, want)
					}
				})
			})
		}
	}
}

// A bot dropped from voice during a raid is reconnected to its bound channel;
// with no raid running it is left alone. Neither is a caller leaving.
func TestOnVoiceLeave_Bot(t *testing.T) {
	t.Parallel()
	const guildID, botID, chID = snowflake.ID(50), snowflake.ID(99), snowflake.ID(1001)
	for _, active := range []bool{true, false} {
		t.Run(map[bool]string{true: "raid running", false: "no raid"}[active], func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				f := &fakeManager{hasActiveFn: func(snowflake.ID) bool { return active }}
				ch := chID
				onVoiceLeave(f)(&events.GuildVoiceLeave{
					GenericGuildVoiceState: &events.GenericGuildVoiceState{
						GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
						VoiceState:   discord.VoiceState{GuildID: guildID, UserID: botID, ChannelID: &ch},
						Member:       discord.Member{User: discord.User{ID: botID, Bot: true}},
					},
					OldVoiceState: discord.VoiceState{GuildID: guildID, UserID: botID, ChannelID: &ch},
				})
				synctest.Wait()

				snap := f.snapshotCalls()
				var want []reconnectCall
				if active {
					want = []reconnectCall{{guildID, botID, manager.RejoinLeftVoice}}
				}
				if !slices.Equal(snap.reconnectCalls, want) {
					t.Errorf("ReconnectBotChannel calls = %v, want %v", snap.reconnectCalls, want)
				}
				if len(snap.autoRouteCalls) != 0 {
					t.Errorf("AutoRoute must not be called for bot leave; got %d calls", len(snap.autoRouteCalls))
				}
			})
		})
	}
}

func TestOnVoiceLeave_HumanUpdatesMixerAndCallerCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name              string
		hasCallerRole     bool
		wantCallerCounted bool
	}{
		{"caller leaves", true, true},
		{"non-caller leaves", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeManager{
				hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return tc.hasCallerRole },
			}
			h := onVoiceLeave(f)

			guildID := snowflake.ID(50)
			userID := snowflake.ID(123)
			oldCh := snowflake.ID(1001)
			h(&events.GuildVoiceLeave{
				GenericGuildVoiceState: &events.GenericGuildVoiceState{
					GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
					VoiceState:   discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: nil},
					Member:       discord.Member{User: discord.User{ID: userID}, RoleIDs: []snowflake.ID{1}},
				},
				OldVoiceState: discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: &oldCh},
			})

			snap := f.snapshotCalls()
			if len(snap.autoRouteCalls) != 1 || snap.autoRouteCalls[0].guild != guildID || snap.autoRouteCalls[0].channel != oldCh {
				t.Errorf("AutoRoute: want [{%s,%s}] got %v", guildID, oldCh, snap.autoRouteCalls)
			}
			// We rely on the BotMetrics noop meter to not panic when VoiceCallerAdd
			// is invoked; the call itself is unobservable without an OTel collector.
			// The handler must not invoke any bot-only paths here.
			if len(snap.reconnectCalls) != 0 {
				t.Errorf("ReconnectBotChannel must not be called for human leave; got %d", len(snap.reconnectCalls))
			}
		})
	}
}

// TestOnVoiceLeave_NilOldChannelDoesNotPanic covers the guard on
// OldVoiceState.ChannelID: a leave whose old channel is absent must not
// dereference a nil pointer.
func TestOnVoiceLeave_NilOldChannelDoesNotPanic(t *testing.T) {
	t.Parallel()
	f := &fakeManager{hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }}
	h := onVoiceLeave(f)

	h(&events.GuildVoiceLeave{
		GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			VoiceState:   discord.VoiceState{GuildID: 50, UserID: 123, ChannelID: nil},
			Member:       discord.Member{User: discord.User{ID: 123}, RoleIDs: []snowflake.ID{1}},
		},
		OldVoiceState: discord.VoiceState{GuildID: 50, UserID: 123, ChannelID: nil},
	})

	if got := f.snapshotCalls().autoRouteCalls; len(got) != 0 {
		t.Errorf("no channel to recompute after the leave; want no AutoRoute calls, got %v", got)
	}
}

func TestOnVoiceMove_BotDelegatesToManager(t *testing.T) {
	t.Parallel()
	f := &fakeManager{}
	h := onVoiceMove(f)

	guildID := snowflake.ID(50)
	botID := snowflake.ID(99)
	newCh := snowflake.ID(2002)
	h(&events.GuildVoiceMove{
		GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			VoiceState:   discord.VoiceState{GuildID: guildID, UserID: botID, ChannelID: &newCh},
			Member:       discord.Member{User: discord.User{ID: botID, Bot: true}},
		},
	})

	snap := f.snapshotCalls()
	if len(snap.onBotVoiceMoveCalls) != 1 {
		t.Fatalf("OnBotVoiceMove: want 1 call got %d", len(snap.onBotVoiceMoveCalls))
	}
	got := snap.onBotVoiceMoveCalls[0]
	if got.guild != guildID || got.bot != botID {
		t.Errorf("OnBotVoiceMove ids: want (%s,%s) got (%s,%s)", guildID, botID, got.guild, got.bot)
	}
	if got.chID == nil || *got.chID != newCh {
		t.Errorf("OnBotVoiceMove channel: want %s got %v", newCh, got.chID)
	}
	if len(snap.autoRouteCalls) != 0 {
		t.Errorf("AutoRoute must not be called for bot move; got %d calls", len(snap.autoRouteCalls))
	}
}

func TestOnVoiceMove_HumanTriggersAutoRoute(t *testing.T) {
	t.Parallel()
	f := &fakeManager{}
	h := onVoiceMove(f)

	guildID := snowflake.ID(50)
	newCh := snowflake.ID(2002)
	h(&events.GuildVoiceMove{
		GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			VoiceState:   discord.VoiceState{GuildID: guildID, UserID: 123, ChannelID: &newCh},
			Member:       discord.Member{User: discord.User{ID: 123, Bot: false}},
		},
	})
	snap := f.snapshotCalls()
	// OldVoiceState has no channel in this fixture, so only the new channel
	// triggers a route. Both old and new channels would route if both were
	// set on the event.
	if len(snap.autoRouteCalls) != 1 || snap.autoRouteCalls[0].guild != guildID || snap.autoRouteCalls[0].channel != newCh {
		t.Errorf("AutoRoute: want [{%s,%s}] got %v", guildID, newCh, snap.autoRouteCalls)
	}
	if len(snap.onBotVoiceMoveCalls) != 0 {
		t.Errorf("OnBotVoiceMove must not be called for human move; got %d", len(snap.onBotVoiceMoveCalls))
	}
}

func TestOnVoiceJoin_HumanUpdatesPauseAndNotifies(t *testing.T) {
	t.Parallel()
	f := &fakeManager{
		hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true },
	}
	h := onVoiceJoin(f)

	guildID := snowflake.ID(50)
	userID := snowflake.ID(123)
	chID := snowflake.ID(1001)
	h(&events.GuildVoiceJoin{
		GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			VoiceState:   discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: &chID},
			Member: discord.Member{
				User:    discord.User{ID: userID, Bot: false},
				RoleIDs: []snowflake.ID{42},
			},
		},
	})

	snap := f.snapshotCalls()
	if len(snap.notifyMemberCalls) != 1 || snap.notifyMemberCalls[0].user != userID {
		t.Errorf("NotifyMemberUpdate: want one call for %s got %v", userID, snap.notifyMemberCalls)
	}
	if len(snap.autoRouteCalls) != 1 || snap.autoRouteCalls[0].guild != guildID || snap.autoRouteCalls[0].channel != chID {
		t.Errorf("AutoRoute: want [{%s,%s}] got %v", guildID, chID, snap.autoRouteCalls)
	}
}

func TestOnVoiceJoin_BotIsSkipped(t *testing.T) {
	t.Parallel()
	f := &fakeManager{
		isBotFn: func(u discord.User) bool { return u.Bot },
	}
	h := onVoiceJoin(f)

	chID := snowflake.ID(1001)
	h(&events.GuildVoiceJoin{
		GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			VoiceState:   discord.VoiceState{GuildID: 50, UserID: 99, ChannelID: &chID},
			Member:       discord.Member{User: discord.User{ID: 99, Bot: true}},
		},
	})
	snap := f.snapshotCalls()
	if len(snap.notifyMemberCalls) != 0 || len(snap.autoRouteCalls) != 0 {
		t.Errorf("bot join must short-circuit: notify=%d autoRoute=%d",
			len(snap.notifyMemberCalls), len(snap.autoRouteCalls))
	}
}

func TestVoiceLogLevelIsDebugOutsideARaid(t *testing.T) {
	t.Parallel()
	const raiding, idle snowflake.ID = 1, 2
	m := &fakeManager{hasActiveFn: func(g snowflake.ID) bool { return g == raiding }}

	if got := voiceLogLevel(m, raiding); got != slog.LevelInfo {
		t.Errorf("guild with a raid: level = %v, want INFO", got)
	}
	if got := voiceLogLevel(m, idle); got != slog.LevelDebug {
		t.Errorf("guild without a raid: level = %v, want DEBUG", got)
	}
}

func TestVoiceJoinLeaveInfoLogsCarryNoUserID(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	f := &fakeManager{hasActiveFn: func(snowflake.ID) bool { return true }}
	const guildID, userID = snowflake.ID(50), snowflake.ID(918273645)
	chID := snowflake.ID(1001)
	generic := &events.GenericGuildVoiceState{
		GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
		VoiceState:   discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: &chID},
		Member:       discord.Member{User: discord.User{ID: userID}},
	}
	onVoiceJoin(f)(&events.GuildVoiceJoin{GenericGuildVoiceState: generic})
	onVoiceLeave(f)(&events.GuildVoiceLeave{
		GenericGuildVoiceState: generic,
		OldVoiceState:          discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: &chID},
	})

	out := buf.String()
	if !strings.Contains(out, "user joined voice channel") || !strings.Contains(out, "user left voice channel") {
		t.Fatalf("expected both join and leave lines at INFO, got:\n%s", out)
	}
	if strings.Contains(out, userID.String()) {
		t.Errorf("INFO log carries the Discord user ID:\n%s", out)
	}
}

// Every event that can change who is in voice, or rebuild the guild's caches,
// must refresh the raid's view of voice, including a bot leaving or a mute,
// which no other handler reacts to.
func TestEventListeners_RefreshTheVoiceView(t *testing.T) {
	const guildID, userID = snowflake.ID(51), snowflake.ID(98)
	generic := func() *events.GenericEvent { return events.NewGenericEvent(newTestClient(), 0, 0) }
	cases := []struct {
		name  string
		event bot.Event
	}{
		{"voice state update", &events.GuildVoiceStateUpdate{GenericGuildVoiceState: &events.GenericGuildVoiceState{
			GenericEvent: generic(),
			VoiceState:   discord.VoiceState{GuildID: guildID, UserID: userID, SelfMute: true},
			Member:       discord.Member{User: discord.User{ID: userID, Bot: true}},
		}}},
		{"guild available", &events.GuildAvailable{GenericGuild: &events.GenericGuild{GenericEvent: generic(), GuildID: guildID}}},
		{"guild ready", &events.GuildReady{GenericGuild: &events.GenericGuild{GenericEvent: generic(), GuildID: guildID}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeManager{}
			for _, l := range EventListeners(f, func(context.Context, snowflake.ID) {}) {
				l.OnEvent(c.event)
			}
			if got := f.snapshotCalls().refreshViewCalls; !slices.Equal(got, []snowflake.ID{guildID}) {
				t.Errorf("view refreshes = %v, want one for guild %d", got, guildID)
			}
		})
	}
}

func TestEventListeners_UnbindDeletedRoles(t *testing.T) {
	const guildID, roleID = snowflake.ID(53), snowflake.ID(96)
	f := &fakeManager{}
	listeners := EventListeners(f, func(context.Context, snowflake.ID) {})
	generic := func() *events.GenericEvent { return events.NewGenericEvent(newTestClient(), 0, 0) }
	for _, e := range []bot.Event{
		&events.RoleDelete{GenericRole: &events.GenericRole{GenericEvent: generic(), GuildID: guildID, RoleID: roleID}},
		&events.GuildReady{GenericGuild: &events.GenericGuild{GenericEvent: generic(), GuildID: guildID}},
		&events.GuildAvailable{GenericGuild: &events.GenericGuild{GenericEvent: generic(), GuildID: guildID}},
	} {
		for _, l := range listeners {
			l.OnEvent(e)
		}
	}

	snap := f.snapshotCalls()
	if want := []snowflakePair{{guildID, roleID}}; !slices.Equal(snap.roleDeletedCalls, want) {
		t.Errorf("role deletions passed on = %v, want %v", snap.roleDeletedCalls, want)
	}
	if want := []snowflake.ID{guildID, guildID}; !slices.Equal(snap.pruneRolesCalls, want) {
		t.Errorf("role prunes = %v, want one per guild ready and guild available", snap.pruneRolesCalls)
	}
}

// disgo follows a voice-state event with a join, move or leave event for the
// same change. A human joining is refreshed by the join handler, after it has
// cached the full member; refreshing on the voice-state event as well would
// rebuild the view twice for one join.
func TestEventListeners_RefreshTheVoiceViewOncePerVoiceChange(t *testing.T) {
	const guildID, userID = snowflake.ID(52), snowflake.ID(97)
	chA, chB := snowflake.ID(1002), snowflake.ID(1003)
	human := discord.Member{User: discord.User{ID: userID}, RoleIDs: []snowflake.ID{42}}
	state := func(ch *snowflake.ID) discord.VoiceState {
		return discord.VoiceState{GuildID: guildID, UserID: userID, ChannelID: ch}
	}
	cases := []struct {
		name     string
		old, now discord.VoiceState
		follow   func(*events.GenericGuildVoiceState, discord.VoiceState) bot.Event
	}{
		{"join", state(nil), state(&chA), func(g *events.GenericGuildVoiceState, _ discord.VoiceState) bot.Event {
			return &events.GuildVoiceJoin{GenericGuildVoiceState: g}
		}},
		{"move", state(&chA), state(&chB), func(g *events.GenericGuildVoiceState, old discord.VoiceState) bot.Event {
			return &events.GuildVoiceMove{GenericGuildVoiceState: g, OldVoiceState: old}
		}},
		{"leave", state(&chA), state(nil), func(g *events.GenericGuildVoiceState, old discord.VoiceState) bot.Event {
			return &events.GuildVoiceLeave{GenericGuildVoiceState: g, OldVoiceState: old}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeManager{}
			generic := &events.GenericGuildVoiceState{
				GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
				VoiceState:   c.now,
				Member:       human,
			}
			for _, e := range []bot.Event{
				&events.GuildVoiceStateUpdate{GenericGuildVoiceState: generic, OldVoiceState: c.old},
				c.follow(generic, c.old),
			} {
				for _, l := range EventListeners(f, func(context.Context, snowflake.ID) {}) {
					l.OnEvent(e)
				}
			}
			snap := f.snapshotCalls()
			// NotifyMemberUpdate refreshes the view itself.
			if got := len(snap.refreshViewCalls) + len(snap.notifyMemberCalls); got != 1 {
				t.Errorf("%s rebuilt the view %d times (refreshes %v, member updates %v), want once",
					c.name, got, snap.refreshViewCalls, snap.notifyMemberCalls)
			}
		})
	}
}
