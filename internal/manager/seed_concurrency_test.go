package manager

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/store"
)

type fixedPool struct{ emptyPool }

func (fixedPool) GetIDs() []snowflake.ID { return []snowflake.ID{701, 702, 703} }

func (p fixedPool) GetClientByID(id snowflake.ID) (*bot.Client, bool) {
	caches := cache.New()
	caches.SetSelfUser(discord.OAuth2User{User: discord.User{ID: id}})
	return &bot.Client{Caches: caches}, true
}

// seedRest is a Discord where only the members in present are in a guild. Every
// member lookup first passes onLookup, which a test uses to hold lookups in
// flight.
type seedRest struct {
	rest.Rest
	requests atomic.Int32
	onLookup func()
	present  map[snowflake.ID]bool

	mu            sync.Mutex
	memberLookups map[snowflake.ID]int
}

func (r *seedRest) GetMember(guildID, userID snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	r.requests.Add(1)
	r.mu.Lock()
	if r.memberLookups == nil {
		r.memberLookups = make(map[snowflake.ID]int)
	}
	r.memberLookups[userID]++
	r.mu.Unlock()
	if r.onLookup != nil {
		r.onLookup()
	}
	if !r.present[userID] {
		return nil, errors.New("unknown member")
	}
	return &discord.Member{GuildID: guildID, User: discord.User{ID: userID}}, nil
}

func (r *seedRest) GetGuildChannels(snowflake.ID, ...rest.RequestOpt) ([]discord.GuildChannel, error) {
	r.requests.Add(1)
	return nil, nil
}

func newSeedService(rst *seedRest) *Service {
	return &Service{
		statuses:    make(map[snowflake.ID]*guild.Status),
		store:       store.NewInMemoryStore(),
		poolSvc:     fixedPool{},
		ownerClient: &bot.Client{Caches: cache.New(cache.WithCaches(cache.FlagsAll)), Rest: rst},
		ownerBotID:  testBotID,
		reconnect:   newReconnectState(),
	}
}

// After a restart the member cache is cold, so seeding a guild costs one REST
// round trip per pool bot.
// Seeding the guilds one after another makes the window in which /setup shows no
// speakers grow with the number of guilds; observed in production 2026-11-01,
// where two restarts left the guilds unseeded for 8 and 4 minutes.
//
// Guilds have independent REST rate-limit buckets, so seeding them must overlap:
// every guild's first lookup is held until all four are in flight.
func TestSeedExistingSpeakers_SeedsGuildsConcurrently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		guilds := []snowflake.ID{11, 12, 13, 14}
		allInFlight := newMeetingPoint(len(guilds))
		rst := &seedRest{onLookup: func() { allInFlight.arrive(t) }}

		newSeedService(rst).SeedExistingSpeakers(guilds)
	})
}

// The setup UI calls EnsureGuildReady while the startup seeding may still be
// working through the same guild. Running a second seeding alongside it repeats
// every lookup against a rate-limit bucket the first one is already draining.
func TestEnsureGuildReady_JoinsSeedingAlreadyInFlight(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		baseline := &seedRest{}
		newSeedService(baseline).SeedExistingSpeakers([]snowflake.ID{11})
		perSeeding := baseline.requests.Load()

		hold := make(chan struct{})
		rst := &seedRest{onLookup: func() { <-hold }}
		m := newSeedService(rst)
		startup := make(chan struct{})
		go func() {
			m.SeedExistingSpeakers([]snowflake.ID{11})
			close(startup)
		}()
		synctest.Wait()

		ensured := make(chan struct{})
		go func() {
			m.EnsureGuildReady(11)
			close(ensured)
		}()
		synctest.Wait()
		close(hold)
		<-startup
		<-ensured

		if got := rst.requests.Load(); got != perSeeding {
			t.Errorf("REST requests = %d, want %d: EnsureGuildReady repeated the lookups of a seeding already in flight", got, perSeeding)
		}
	})
}

// Discord limits member reads per guild, so every extra read in a guild's
// seeding burst brings it closer to a 429. After a deploy each pool bot was
// read twice per guild: once to check membership and again to warm the cache,
// because neither step kept what the other learned (2026-12-06: 35 member-read
// 429s right after each of two deploys).
func TestSeedGuild_ReadsEachMemberOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const inGuild = snowflake.ID(702)
		rst := &seedRest{present: map[snowflake.ID]bool{testBotID: true, inGuild: true}}
		m := newSeedService(rst)

		m.SeedExistingSpeakers([]snowflake.ID{11})

		for _, id := range append([]snowflake.ID{testBotID}, fixedPool{}.GetIDs()...) {
			if got := rst.memberLookups[id]; got != 1 {
				t.Errorf("member %d read %d times while seeding one guild, want 1", id, got)
			}
		}
		speakers, err := m.snapshotSpeakers(11)
		if err != nil {
			t.Fatalf("snapshotSpeakers: %v", err)
		}
		if len(speakers) != 1 || speakers[0].ID != inGuild {
			t.Errorf("registered speakers = %v, want only the pool bot in the guild (%d)", speakers, inGuild)
		}
	})
}
