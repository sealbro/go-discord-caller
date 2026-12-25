package manager

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/raid/pipeline"
)

// heldUndeafenRest accepts every deafen and holds every undeafen until release
// is closed, the way the guild's shared member-update rate limit makes each
// one wait its turn.
type heldUndeafenRest struct {
	rest.Rest
	release   chan struct{}
	undeafens atomic.Int32
}

func (r *heldUndeafenRest) UpdateMember(_, _ snowflake.ID, u discord.MemberUpdate, _ ...rest.RequestOpt) (*discord.Member, error) {
	if u.Deaf != nil && !*u.Deaf {
		r.undeafens.Add(1)
		<-r.release
	}
	return &discord.Member{}, nil
}

// Speakers leave as soon as the raid stops. Undeafening them first queued one
// member update per bot on the guild's rate limit, so the last bot left
// seconds after /stop. The flag is left for the next join to set.
func TestStopLeavesWithoutUndeafening(t *testing.T) {
	synctest.Test(t, testStopLeavesWithoutUndeafening)
}

func testStopLeavesWithoutUndeafening(t *testing.T) {
	const (
		speakerID = snowflake.ID(520)
		channelID = snowflake.ID(521)
	)
	r := &heldUndeafenRest{release: make(chan struct{})}
	defer close(r.release)
	conn := &fakeVoiceConn{channelID: channelID}
	m := oneSpeakerService(t, speakerID, channelID, &fakeVoiceManager{conn: conn}, r, channelID)

	ctx := context.Background()
	setup, err := m.setupSpeakers(ctx, testGuildID, guild.RaidModeOneCaller, nil, m.metrics.ForGuild(ctx, testGuildID), time.Now())
	if err != nil {
		t.Fatalf("setupSpeakers: %v", err)
	}
	synctest.Wait()

	go setup.SpeakerCleanup()
	synctest.Wait()

	if conn.closeCount() == 0 {
		t.Error("speaker still in voice after stop: teardown waits on a member update before it leaves")
	}
	if got := r.undeafens.Load(); got != 0 {
		t.Errorf("stop sent %d undeafen request(s), want 0", got)
	}
}

// A capture speaker hears only while a caller is in its channel, and the deaf
// controller undeafens it the moment one arrives. So a flag the last raid left
// set is cleared at join only when its channel already has a caller: anything
// else would queue a member update on the guild's rate limit, and hold the
// owner's join, for a bot that has nobody to hear.
func TestCaptureJoinUndeafensOnlyWithACaller(t *testing.T) {
	cases := []struct {
		name         string
		callerInRoom bool
		wantUndeafen bool
	}{
		{"caller in the channel", true, true},
		{"empty channel", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const callerID = snowflake.ID(522)
				f := withCallerRole(newCallerRoleFixture(t))
				channel := roleTestChannels[testGuildID][1]
				f.caches.AddVoiceState(discord.VoiceState{GuildID: testGuildID, ChannelID: &channel, UserID: roleTestSpeakerID, GuildDeaf: true})
				if tc.callerInRoom {
					putInVoice(f, callerID, channel, false, roleTestCallerRoleID)
				}
				deafs := &deafRest{}
				f.m.ownerClient.Rest = deafs
				view := openView(t, f.m, testGuildID)
				filter := f.m.buildAllowUserFilter(testGuildID, view, StartOptions{})

				ctx := context.Background()
				setup, err := f.m.setupSpeakers(ctx, testGuildID, guild.RaidModeGuildCaller, filter, f.m.metrics.ForGuild(ctx, testGuildID), time.Now())
				if err != nil {
					t.Fatalf("setupSpeakers: %v", err)
				}
				undeafened := deafs.has(deafEvent{roleTestSpeakerID, false})
				setup.SpeakerCleanup()
				synctest.Wait()

				if undeafened != tc.wantUndeafen {
					t.Errorf("speaker undeafened at join = %v, want %v (changes %v)", undeafened, tc.wantUndeafen, deafs.changes)
				}
			})
		})
	}
}

// heldDeafenRest holds every deafen request until release is closed, the way
// the guild's shared member-update rate limit makes each one wait its turn.
type heldDeafenRest struct {
	rest.Rest
	release chan struct{}
	deafens atomic.Int32
}

func (r *heldDeafenRest) UpdateMember(_, _ snowflake.ID, u discord.MemberUpdate, _ ...rest.RequestOpt) (*discord.Member, error) {
	if u.Deaf == nil {
		return &discord.Member{}, nil
	}
	if !*u.Deaf {
		return &discord.Member{}, nil
	}
	r.deafens.Add(1)
	<-r.release
	return &discord.Member{}, nil
}

// The owner joins only after every speaker's setup returns, so a speaker
// setup that waits for its server-deafen holds the whole raid start behind the
// guild's member-update rate limit. The deafen only saves decrypt work and must
// still be sent.
func TestSpeakerSetupDoesNotWaitForDeafen(t *testing.T) {
	synctest.Test(t, testSpeakerSetupDoesNotWaitForDeafen)
}

func testSpeakerSetupDoesNotWaitForDeafen(t *testing.T) {
	const (
		speakerID = snowflake.ID(540)
		channelID = snowflake.ID(541)
	)
	r := &heldDeafenRest{release: make(chan struct{})}
	m := oneSpeakerService(t, speakerID, channelID, &fakeVoiceManager{conn: &fakeVoiceConn{channelID: channelID}}, r, channelID)

	ctx := context.Background()
	var (
		setup *pipeline.Setup
		err   error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		setup, err = m.setupSpeakers(ctx, testGuildID, guild.RaidModeOneCaller, nil, m.metrics.ForGuild(ctx, testGuildID), time.Now())
	}()
	synctest.Wait()

	returned := false
	select {
	case <-done:
		returned = true
	default:
	}
	deafensSent := r.deafens.Load()
	close(r.release)
	<-done
	if err != nil {
		t.Fatalf("setupSpeakers: %v", err)
	}
	setup.SpeakerCleanup()

	if !returned {
		t.Error("speaker setup waited for the server-deafen request; the owner's join is held behind the member-update rate limit")
	}
	if deafensSent != 1 {
		t.Errorf("deafen requests sent during setup = %d, want 1", deafensSent)
	}
}

// overlapRest holds every member update until release is closed and records
// the most that were in flight at once, per guild.
type overlapRest struct {
	rest.Rest
	release chan struct{}

	mu       sync.Mutex
	inFlight map[snowflake.ID]int
	most     map[snowflake.ID]int
}

func (r *overlapRest) UpdateMember(guildID, _ snowflake.ID, _ discord.MemberUpdate, _ ...rest.RequestOpt) (*discord.Member, error) {
	r.mu.Lock()
	r.inFlight[guildID]++
	r.most[guildID] = max(r.most[guildID], r.inFlight[guildID])
	r.mu.Unlock()
	<-r.release
	r.mu.Lock()
	r.inFlight[guildID]--
	r.mu.Unlock()
	return &discord.Member{}, nil
}

// Every member update of a guild shares one disgo REST bucket, and disgo
// v0.21.0's rate limiter reads that bucket unsynchronised while another request
// on it is in flight (a debug log in Wait, before the bucket lock; seen by the
// race detector in integration). The bucket runs them one at a time anyway, so
// a guild's deaf changes go out one at a time and never overlap there. Other
// guilds have their own bucket and must not wait.
func TestMemberUpdatesOfAGuildDoNotOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const otherGuildID = snowflake.ID(791)
		r := &overlapRest{release: make(chan struct{}), inFlight: map[snowflake.ID]int{}, most: map[snowflake.ID]int{}}
		m := oneSpeakerService(t, snowflake.ID(792), snowflake.ID(793), &fakeVoiceManager{}, r)

		var wg sync.WaitGroup
		for _, c := range []struct{ guildID, speakerID snowflake.ID }{
			{testGuildID, 794}, {testGuildID, 795}, {testGuildID, 796}, {otherGuildID, 797},
		} {
			wg.Go(func() {
				if err := m.ensureSpeakerDeaf(context.Background(), c.guildID, c.speakerID, true); err != nil {
					t.Errorf("ensureSpeakerDeaf: %v", err)
				}
			})
		}
		synctest.Wait()
		r.mu.Lock()
		otherInFlight := r.inFlight[otherGuildID]
		r.mu.Unlock()
		close(r.release)
		wg.Wait()

		if got := r.most[testGuildID]; got != 1 {
			t.Errorf("%d member updates of one guild were in flight at once, want 1: they race inside disgo's shared REST bucket", got)
		}
		if otherInFlight != 1 {
			t.Errorf("another guild's member update was not in flight while the first guild's were held: guilds must not wait for each other")
		}
	})
}
