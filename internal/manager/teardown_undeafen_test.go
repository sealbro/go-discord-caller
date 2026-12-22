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

// memberUpdateRecorder accepts every member update and records the deaf
// changes, per member.
type memberUpdateRecorder struct {
	rest.Rest
	mu        sync.Mutex
	undeafens map[snowflake.ID]int
}

func (r *memberUpdateRecorder) UpdateMember(_ snowflake.ID, userID snowflake.ID, u discord.MemberUpdate, _ ...rest.RequestOpt) (*discord.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.Deaf != nil && !*u.Deaf {
		r.undeafens[userID]++
	}
	return &discord.Member{}, nil
}

// A speaker deafened at join is undeafened once at teardown, before it leaves:
// Discord rejects the update once the member is out of voice. A second request
// would only spend the guild's member-update rate limit.
func TestTeardownUndeafensASpeakerOnce(t *testing.T) {
	const (
		speakerID = snowflake.ID(520)
		channelID = snowflake.ID(521)
	)
	rec := &memberUpdateRecorder{undeafens: map[snowflake.ID]int{}}
	conn := &fakeVoiceConn{channelID: channelID}
	undeafenedBeforeLeave := false
	conn.setOnClose(func() {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		undeafenedBeforeLeave = rec.undeafens[speakerID] > 0
	})
	m := oneSpeakerService(t, speakerID, channelID, &fakeVoiceManager{conn: conn}, rec, channelID)

	if err := runOneCallerSetup(m); err != nil {
		t.Fatalf("setupSpeakers: %v", err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if got := rec.undeafens[speakerID]; got != 1 {
		t.Errorf("speaker undeafened %d times at teardown, want 1", got)
	}
	if !undeafenedBeforeLeave {
		t.Error("speaker left voice before it was undeafened; the flag would stay set on the member")
	}
}

// Deleting a voice channel disconnects the speaker bound to it, and Discord
// rejects a member voice-state update for a member out of voice (40032). The
// raid must stop owning that bot's deaf flag, or teardown spends a request,
// and a slot of the undeafen budget, on an update that cannot succeed.
func TestTeardownSkipsSpeakerWhoseChannelWasDeleted(t *testing.T) {
	const (
		speakerID = snowflake.ID(530)
		channelID = snowflake.ID(531)
	)
	rec := &memberUpdateRecorder{undeafens: map[snowflake.ID]int{}}
	m := oneSpeakerService(t, speakerID, channelID, &fakeVoiceManager{conn: &fakeVoiceConn{channelID: channelID}}, rec, channelID)

	ctx := context.Background()
	setup, err := m.setupSpeakers(ctx, testGuildID, guild.RaidModeOneCaller, nil, m.metrics.ForGuild(ctx, testGuildID), time.Now())
	if err != nil {
		t.Fatalf("setupSpeakers: %v", err)
	}
	m.ChannelDeleted(testGuildID, channelID)
	setup.SpeakerCleanup()

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if got := rec.undeafens[speakerID]; got != 0 {
		t.Errorf("teardown sent %d undeafen request(s) for a speaker whose channel was deleted, want 0", got)
	}
}

// heldDeafenRest holds every deafen request until release is closed, the way
// the guild's shared member-update rate limit makes each one wait its turn.
type heldDeafenRest struct {
	rest.Rest
	release   chan struct{}
	deafens   atomic.Int32
	undeafens atomic.Int32
}

func (r *heldDeafenRest) UpdateMember(_, _ snowflake.ID, u discord.MemberUpdate, _ ...rest.RequestOpt) (*discord.Member, error) {
	if u.Deaf == nil {
		return &discord.Member{}, nil
	}
	if !*u.Deaf {
		r.undeafens.Add(1)
		return &discord.Member{}, nil
	}
	r.deafens.Add(1)
	<-r.release
	return &discord.Member{}, nil
}

// The owner joins only after every speaker's setup returns, so a speaker
// setup that waits for its server-deafen holds the whole raid start behind the
// guild's member-update rate limit. The deafen only saves decrypt work and must
// still be sent, and undone at teardown.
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
	if got := r.undeafens.Load(); got != 1 {
		t.Errorf("speaker undeafened %d times at teardown, want 1", got)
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
