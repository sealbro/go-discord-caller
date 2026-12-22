package manager

import (
	"context"
	"log/slog"
	"testing"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/bot/handlers"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/store"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const otherGuildID = snowflake.ID(5002)

type guildMetricHarness struct {
	t      *testing.T
	svc    *Service
	client *bot.Client
	reader *sdkmetric.ManualReader
}

func newGuildMetricHarness(t *testing.T) *guildMetricHarness {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	metrics, err := telemetry.NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("guild_metric_test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	client := &bot.Client{Caches: cache.New(cache.WithCaches(cache.FlagsAll))}
	client.EventManager = bot.NewEventManager(client, bot.WithGatewayHandlers(handlers.GetGatewayHandlers()))
	client.MemberChunkingManager = bot.NewMemberChunkingManager(client, slog.Default(), bot.MemberChunkingFilterNone)
	svc := &Service{
		statuses:    make(map[snowflake.ID]*guild.Status),
		store:       store.NewInMemoryStore(),
		poolSvc:     emptyPool{},
		ownerClient: client,
		ownerBotID:  testBotID,
		metrics:     metrics,
	}
	if err := metrics.Bot.RegisterGuilds(svc.observeGuilds); err != nil {
		t.Fatalf("RegisterGuilds: %v", err)
	}
	return &guildMetricHarness{t: t, svc: svc, client: client, reader: reader}
}

func (h *guildMetricHarness) joinGuild(id snowflake.ID) {
	h.svc.mu.Lock()
	h.svc.statuses[id] = guild.NewStatus(id, testBotID)
	h.svc.mu.Unlock()
	handlers.GetGatewayHandlers()[gateway.EventTypeGuildCreate].
		HandleGatewayEvent(h.client, 0, 0, gateway.EventGuildCreate{GatewayGuild: discord.GatewayGuild{
			Guild: discord.Guild{ID: id, Name: testGuildName(id)},
		}})
}

func testGuildName(id snowflake.ID) string { return "guild-" + id.String() }

func (h *guildMetricHarness) leaveGuild(id snowflake.ID) {
	handlers.GetGatewayHandlers()[gateway.EventTypeGuildDelete].
		HandleGatewayEvent(h.client, 0, 0, gateway.EventGuildDelete{ID: id})
}

// guildBots collects gdc.discord.guild: the bot count per guild, keyed by ID.
func (h *guildMetricHarness) guildBots() map[snowflake.ID]metricdata.DataPoint[int64] {
	h.t.Helper()
	var rm metricdata.ResourceMetrics
	if err := h.reader.Collect(context.Background(), &rm); err != nil {
		h.t.Fatalf("Collect: %v", err)
	}
	out := map[snowflake.ID]metricdata.DataPoint[int64]{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != "gdc.discord.guild" {
				continue
			}
			gauge, ok := md.Data.(metricdata.Gauge[int64])
			if !ok {
				h.t.Fatalf("gdc.discord.guild: unexpected data type %T", md.Data)
			}
			for _, dp := range gauge.DataPoints {
				v, _ := dp.Attributes.Value(attribute.Key("guild_id"))
				id, err := snowflake.Parse(v.AsString())
				if err != nil {
					h.t.Fatalf("guild_id %q: %v", v.AsString(), err)
				}
				if _, dup := out[id]; dup {
					h.t.Fatalf("gdc.discord.guild: more than one series for guild %s", id)
				}
				out[id] = dp
			}
		}
	}
	return out
}

// TestGuildMetric_FollowsGuildMembership: the guild state is created when the bot
// joins a guild but nothing removed it when the bot left, so the bot count kept
// reporting the guild until the process restarted.
func TestGuildMetric_FollowsGuildMembership(t *testing.T) {
	t.Parallel()
	h := newGuildMetricHarness(t)

	h.joinGuild(testGuildID)
	if got := h.guildBots(); !hasGuild(got, testGuildID) {
		t.Fatalf("after joining: guild %s missing from gdc.discord.guild, got %v", testGuildID, got)
	}

	h.joinGuild(otherGuildID)
	h.leaveGuild(testGuildID)

	got := h.guildBots()
	if hasGuild(got, testGuildID) {
		t.Errorf("after leaving: guild %s still reported by gdc.discord.guild", testGuildID)
	}
	if !hasGuild(got, otherGuildID) {
		t.Errorf("after leaving another guild: guild %s dropped from gdc.discord.guild", otherGuildID)
	}
}

func hasGuild(points map[snowflake.ID]metricdata.DataPoint[int64], id snowflake.ID) bool {
	_, ok := points[id]
	return ok
}

func TestForgetGuild_DropsGuildState(t *testing.T) {
	t.Parallel()
	h := newGuildMetricHarness(t)
	h.joinGuild(testGuildID)
	h.joinGuild(otherGuildID)

	h.svc.ForgetGuild(context.Background(), testGuildID)

	h.svc.mu.RLock()
	defer h.svc.mu.RUnlock()
	if _, kept := h.svc.statuses[testGuildID]; kept {
		t.Errorf("guild %s state kept after the bot left", testGuildID)
	}
	if _, kept := h.svc.statuses[otherGuildID]; !kept {
		t.Errorf("guild %s state dropped by another guild's leave", otherGuildID)
	}
}

// The privacy policy promises a server's stored setup is deleted when the bot
// is removed from it.
func TestForgetGuild_DeletesStoredSetup(t *testing.T) {
	t.Parallel()
	h := newGuildMetricHarness(t)
	const speaker, channel, role = snowflake.ID(5101), snowflake.ID(5102), snowflake.ID(5103)
	st := h.svc.store
	for _, g := range []snowflake.ID{testGuildID, otherGuildID} {
		h.joinGuild(g)
		st.BindChannel(g, speaker, channel)
		st.BindRole(g, store.RoleTypeCaller, role)
		st.GetOrCreateAllyCode(g)
		st.BindLocale(g, "de")
		st.SetSpeakerEnabled(g, speaker, false)
		st.SetPriorityModeDefault(g, true)
		st.SetDefaultMode(g, "many")
	}

	h.svc.ForgetGuild(context.Background(), testGuildID)

	if got := storedSetup(st, testGuildID, speaker); len(got) > 0 {
		t.Errorf("guild %s setup kept after the bot left: %v", testGuildID, got)
	}
	if got := storedSetup(st, otherGuildID, speaker); len(got) != 7 {
		t.Errorf("guild %s setup = %v after another guild's leave, want all 7 fields", otherGuildID, got)
	}
}

func storedSetup(st store.Store, guildID, speaker snowflake.ID) []string {
	var kept []string
	if _, ok := st.GetBoundChannel(guildID, speaker); ok {
		kept = append(kept, "channel")
	}
	if _, ok := st.GetBoundRole(guildID, store.RoleTypeCaller); ok {
		kept = append(kept, "role")
	}
	if _, ok := st.GetAllyCode(guildID); ok {
		kept = append(kept, "relay code")
	}
	if _, ok := st.GetLocale(guildID); ok {
		kept = append(kept, "locale")
	}
	if !st.IsSpeakerEnabled(guildID, speaker) {
		kept = append(kept, "speaker disabled")
	}
	if st.PriorityModeDefault(guildID) {
		kept = append(kept, "priority default")
	}
	if st.DefaultMode(guildID) != "" {
		kept = append(kept, "default mode")
	}
	return kept
}

// gdc.discord.guild is the one per-guild series: it names the guild for
// dashboard joins and its value is how many bots the guild has, so cardinality
// does not grow with the pool and no bot's user ID is exported.
func TestGuildMetric_CountsBotsAndNamesTheGuild(t *testing.T) {
	t.Parallel()
	h := newGuildMetricHarness(t)
	h.svc.poolSvc = fixedPool{}

	h.joinGuild(testGuildID)
	h.svc.mu.Lock()
	h.svc.statuses[testGuildID].Speakers[701] = &guild.Speaker{ID: 701, Enabled: true}
	h.svc.statuses[testGuildID].Speakers[702] = &guild.Speaker{ID: 702, Enabled: true}
	h.svc.mu.Unlock()
	h.joinGuild(otherGuildID)

	got := h.guildBots()
	point, ok := got[testGuildID]
	if !ok {
		t.Fatalf("guild %s missing from gdc.discord.guild, got %v", testGuildID, got)
	}
	if want := int64(3); point.Value != want {
		t.Errorf("want %d bots (owner and two speakers), got %d", want, point.Value)
	}
	if name, _ := point.Attributes.Value(attribute.Key("guild_name")); name.AsString() != testGuildName(testGuildID) {
		t.Errorf("guild_name = %q, want %q", name.AsString(), testGuildName(testGuildID))
	}
	if _, named := point.Attributes.Value(attribute.Key("user_id")); named {
		t.Errorf("gdc.discord.guild carries a user_id label: %v", point.Attributes)
	}
	if want := int64(1); got[otherGuildID].Value != want {
		t.Errorf("guild with no speakers: want %d bot (the owner), got %d", want, got[otherGuildID].Value)
	}
}
