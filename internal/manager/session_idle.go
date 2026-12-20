package manager

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// sessionPresenceInterval is how often the watcher checks whether the session's
// channels still have users. The auto-stop decision only needs minute-level
// granularity, so a 1-minute poll keeps the cost negligible.
const sessionPresenceInterval = time.Minute

// occupancyProbe is what the watcher reads from the owner bot's view of voice.
type occupancyProbe interface {
	// EnumerateCallers lists callers in the channel, muted or not.
	EnumerateCallers(channelID, roleID snowflake.ID) []snowflake.ID
	// EnumerateUnmutedCallers lists the callers who are not self-muted or
	// server-muted.
	EnumerateUnmutedCallers(channelID, roleID snowflake.ID) []snowflake.ID
	// Listeners lists every non-bot member in the channel.
	Listeners(channelID snowflake.ID) []snowflake.ID
	// Unidentified counts occupants Listeners and the caller lookups skip
	// because their member is not cached.
	Unidentified(channelID snowflake.ID) int
}

// idleStopTimeout bounds the auto-stop teardown. The session context is torn
// down inside it, so the stop cannot borrow the session's own context.
const idleStopTimeout = 30 * time.Second

// sessionPresenceWatcher stops a voice raid session once it has gone idleTimeout
// without anything to relay: no caller speaking, or no one in a speaker channel
// to hear them.
//
// Without a caller nothing is captured, so every speaker is deafened and nobody
// is relayed; a muted or silent caller sends nothing; and only people in the
// speakers' channels hear the bot — anyone in the caller's own channel hears the
// caller directly. Other members do not keep a session alive by themselves.
//
// A session that shares its audio with other servers is judged on callers alone,
// muted or silent: their members are out of this bot's sight, so who is speaking and
// who is listening there cannot be told from here.
type sessionPresenceWatcher struct {
	guildID  snowflake.ID
	channels []snowflake.ID
	probe    occupancyProbe
	// callerRole returns the bound caller role, or 0 when there is none.
	callerRole func() snowflake.ID
	// stop must run the full teardown, not just a context cancel: only
	// GuildVoice.Leave cancels the registered audio sender, and one left
	// behind polls its closed provider 50×/s for the life of the process.
	stop        func()
	idleTimeout time.Duration
	// sharesRelay reports whether other servers are attached to this session.
	// Nil means none.
	sharesRelay func() bool
	// listenerChannels are the channels a bot plays audio into.
	listenerChannels []snowflake.ID
	// lastHeard returns when a caller's audio last reached the session. Nil
	// means unknown, and speech is assumed.
	lastHeard func() time.Time
}

// hasCaller reports whether a role-bearing caller is in any watched channel.
func (w *sessionPresenceWatcher) hasCaller() bool {
	role := w.callerRole()
	return slices.ContainsFunc(w.channels, func(ch snowflake.ID) bool {
		return len(w.probe.EnumerateCallers(ch, role)) > 0
	})
}

// hasAudience reports whether an unmuted caller has someone in a listener
// channel other than their own to hear them through the bot. A caller in a
// speaker channel counts for the callers elsewhere.
func (w *sessionPresenceWatcher) hasAudience() bool {
	role := w.callerRole()
	for _, ch := range w.channels {
		if len(w.probe.EnumerateUnmutedCallers(ch, role)) == 0 {
			continue
		}
		heard := slices.ContainsFunc(w.listenerChannels, func(lc snowflake.ID) bool {
			return lc != ch && len(w.probe.Listeners(lc)) > 0
		})
		if heard {
			return true
		}
	}
	return false
}

// spokeRecently reports whether a caller's audio arrived within the last poll
// interval. Discord sends nothing while a member is quiet, so callers who stay
// in voice without speaking show up only here.
func (w *sessionPresenceWatcher) spokeRecently(interval time.Duration) bool {
	if w.lastHeard == nil {
		return true
	}
	return time.Since(w.lastHeard()) < interval
}

// busy reports whether the session still has something to relay.
//
// Speech is taken from the audio path, while callers and their audience come
// from the service's own caches. Speech can therefore only make a session idle
// sooner: it never keeps one alive without callers and listeners in voice.
func (w *sessionPresenceWatcher) busy(interval time.Duration) bool {
	if w.sharesRelay != nil && w.sharesRelay() {
		return w.hasCaller()
	}
	return w.spokeRecently(interval) && w.hasAudience()
}

type idleReason string

const (
	idleNoCaller     idleReason = "no_caller"
	idleCallersMuted idleReason = "callers_muted"
	idleNoListener   idleReason = "no_listener"
	idleCallerSilent idleReason = "callers_silent"
)

// idleReport is what the watcher saw when it stopped a session.
type idleReport struct {
	reason         idleReason
	callers        int
	unmutedCallers int
	listeners      int
	unidentified   int
	lastSpeech     string
}

func (w *sessionPresenceWatcher) report() idleReport {
	role := w.callerRole()
	r := idleReport{lastSpeech: w.lastSpeechAge()}
	for _, ch := range w.channels {
		r.callers += len(w.probe.EnumerateCallers(ch, role))
		r.unmutedCallers += len(w.probe.EnumerateUnmutedCallers(ch, role))
		r.unidentified += w.probe.Unidentified(ch)
	}
	for _, ch := range w.listenerChannels {
		r.listeners += len(w.probe.Listeners(ch))
	}
	switch {
	case r.callers == 0:
		r.reason = idleNoCaller
	case r.unmutedCallers == 0:
		r.reason = idleCallersMuted
	case !w.hasAudience():
		r.reason = idleNoListener
	default:
		r.reason = idleCallerSilent
	}
	return r
}

func (w *sessionPresenceWatcher) lastSpeechAge() string {
	if w.lastHeard == nil {
		return "unknown"
	}
	at := w.lastHeard()
	if at.IsZero() {
		return "never"
	}
	return time.Since(at).Round(time.Second).String()
}

// Run polls every sessionPresenceInterval until ctx is cancelled or until the
// session has had nothing to relay continuously for w.idleTimeout — in which
// case it stops the session and returns. No-op when idleTimeout <= 0 or no channels
// are provided.
func (w *sessionPresenceWatcher) Run(ctx context.Context) {
	if w.idleTimeout <= 0 || len(w.channels) == 0 {
		return
	}
	interval := min(sessionPresenceInterval, w.idleTimeout)
	t := time.NewTicker(interval)
	defer t.Stop()

	var emptySince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if w.busy(interval) {
				emptySince = time.Time{}
				continue
			}
			if emptySince.IsZero() {
				emptySince = time.Now()
				continue
			}
			if time.Since(emptySince) >= w.idleTimeout {
				r := w.report()
				slog.Info("session idle: no caller speaking to a listener, stopping voice raid",
					slog.String("guildID", w.guildID.String()),
					slog.Duration("idleTimeout", w.idleTimeout),
					slog.String("reason", string(r.reason)),
					slog.Int("callers", r.callers),
					slog.Int("unmutedCallers", r.unmutedCallers),
					slog.Int("listeners", r.listeners),
					slog.Int("unidentified", r.unidentified),
					slog.String("lastSpeech", r.lastSpeech),
				)
				w.stop()
				return
			}
		}
	}
}
