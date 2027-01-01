package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"github.com/sealbro/go-discord-caller/internal/telemetry/spantest"
)

const (
	testGuildID   snowflake.ID = 10
	permAdmin                  = "8"
	permManage                 = "32"
	permNone                   = "0"
	speakerA      snowflake.ID = 501
	boundChannel  snowflake.ID = 900
	selectedRole  snowflake.ID = 300
	componentBtn               = 2
	componentText              = 3
	componentRole              = 6
	componentChan              = 8
)

var en = i18n.MustBundle().For("", discord.LocaleEnglishUS)

// interactionHarness feeds raw interaction payloads through the real router,
// so routes, middleware and handlers run exactly as they do for Discord.
// Initial responses are captured from the responder; follow-ups, which go
// over REST, land on a local HTTP server.
type interactionHarness struct {
	t         *testing.T
	router    *handler.Mux
	client    *bot.Client
	followups chan string
	buttons   chan []string
	handlers  *CommandHandlers
}

type interactionResponse struct {
	typ  discord.InteractionResponseType
	data discord.InteractionResponseData
}

func newInteractionHarness(t *testing.T, m *fakeManager) *interactionHarness {
	t.Helper()
	followups := make(chan string, 4)
	buttons := make(chan []string, 4)
	followUpAPI := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read follow-up: %v", err)
		}
		var msg discord.MessageCreate
		if err := json.Unmarshal(body, &msg); err != nil {
			t.Errorf("decode follow-up: %v", err)
		}
		var raw struct {
			Components []struct {
				Components []struct {
					CustomID string `json:"custom_id"`
					URL      string `json:"url"`
				} `json:"components"`
			} `json:"components"`
		}
		_ = json.Unmarshal(body, &raw)
		var ids []string
		for _, row := range raw.Components {
			for _, c := range row.Components {
				if c.URL != "" {
					ids = append(ids, linkID(c.URL))
					continue
				}
				ids = append(ids, c.CustomID)
			}
		}
		select {
		case buttons <- ids:
		default:
		}
		followups <- msg.Content
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"1","channel_id":"1"}`)),
			Request:    r,
		}, nil
	})

	h := NewCommandHandlers(m, newTestBotMetrics(t), i18n.MustBundle())
	h.SetAboutURL(testAboutURL)
	r := handler.New()
	h.Register(r)
	return &interactionHarness{
		t:      t,
		router: r,
		client: &bot.Client{
			Caches: cache.New(cache.WithCaches(cache.FlagsAll)),
			Logger: slog.New(slog.DiscardHandler),
			Rest: rest.New(rest.NewClient("",
				rest.WithHTTPClient(&http.Client{Transport: followUpAPI}),
				rest.WithRateLimiter(noRateLimit{}),
			)),
		},
		followups: followups,
		buttons:   buttons,
		handlers:  h,
	}
}

func (h *interactionHarness) commandHandlers() *CommandHandlers { return h.handlers }

// noFollowUpNow fails if a REST message was already sent, for code that sends
// synchronously; why names the case that must stay silent.
func (h *interactionHarness) noFollowUpNow(why string) {
	h.t.Helper()
	select {
	case msg := <-h.followups:
		h.t.Fatalf("%s sent a message: %q", why, msg)
	default:
	}
}

// linkID names a link button among a follow-up's component IDs, which link
// buttons do not have.
func linkID(url string) string { return "link:" + url }

// testAboutURL is the page the harness configures, as ABOUT_URL would.
const testAboutURL = "https://example.org/setup-guide"

var guideID = linkID(testAboutURL)

// roundTripFunc answers REST calls in memory, so a harness can run inside a
// synctest bubble, where a real socket is never durably blocked.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// noRateLimit stands in for disgo's rate limiter, whose cleanup goroutine
// never exits and would outlive any bubble it was started in.
type noRateLimit struct{}

func (noRateLimit) MaxRetries() int                                    { return 0 }
func (noRateLimit) Close(context.Context)                              {}
func (noRateLimit) Reset()                                             {}
func (noRateLimit) Wait(context.Context, *rest.CompiledEndpoint) error { return nil }
func (noRateLimit) Unlock(*rest.CompiledEndpoint, *http.Response) error {
	return nil
}

func (h *interactionHarness) dispatch(payload string) interactionResponse {
	h.t.Helper()
	interaction, err := discord.UnmarshalInteraction([]byte(payload))
	if err != nil {
		h.t.Fatalf("unmarshal interaction: %v\n%s", err, payload)
	}
	var got []interactionResponse
	h.router.OnEvent(&events.InteractionCreate{
		GenericEvent: events.NewGenericEvent(h.client, 0, 0),
		Interaction:  interaction,
		Respond: func(typ discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			got = append(got, interactionResponse{typ, data})
			return nil
		},
	})
	if len(got) != 1 {
		h.t.Fatalf("want exactly one interaction response, got %d", len(got))
	}
	return got[0]
}

func (h *interactionHarness) followUp() string {
	h.t.Helper()
	select {
	case msg := <-h.followups:
		return msg
	case <-time.After(2 * time.Second):
		h.t.Fatal("no follow-up message was sent")
		return ""
	}
}

// noFollowUp fails if a follow-up was sent within a minute of the bubble's
// clock, once every handler goroutine has settled. Call it only from inside a
// synctest bubble.
func (h *interactionHarness) noFollowUp() {
	h.t.Helper()
	time.Sleep(time.Minute)
	synctest.Wait()
	select {
	case msg := <-h.followups:
		h.t.Fatalf("unexpected follow-up: %q", msg)
	default:
	}
}

func memberJSON(perms string) string {
	return fmt.Sprintf(`"guild_id":"%s","member":{"user":{"id":"5","username":"op"},"roles":[],"permissions":%q,"joined_at":"2024-01-01T00:00:00Z"}`, testGuildID, perms)
}

const dmUserJSON = `"user":{"id":"5","username":"op"}`

func slashPayload(who, name string, options ...string) string {
	return fmt.Sprintf(`{"id":"1","application_id":"2","type":2,"token":"tok","locale":"en-US",%s,
		"data":{"id":"3","name":%q,"type":1,"options":[%s]}}`, who, name, strings.Join(options, ","))
}

func stringOption(name, value string) string {
	return fmt.Sprintf(`{"name":%q,"type":3,"value":%q}`, name, value)
}

func componentPayload(who, customID string, componentType int, extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return fmt.Sprintf(`{"id":"1","application_id":"2","type":3,"token":"tok","locale":"en-US",%s,
		"message":{"id":"4","channel_id":"6","content":""},
		"data":{"custom_id":%q,"component_type":%d%s}}`, who, customID, componentType, extra)
}

func roleSelectData(roles ...snowflake.ID) string {
	values, resolved := make([]string, 0, len(roles)), make([]string, 0, len(roles))
	for _, r := range roles {
		values = append(values, fmt.Sprintf("%q", r.String()))
		resolved = append(resolved, fmt.Sprintf(`%q:{"id":%q,"name":"r","permissions":"0"}`, r.String(), r.String()))
	}
	return fmt.Sprintf(`"values":[%s],"resolved":{"roles":{%s}}`, strings.Join(values, ","), strings.Join(resolved, ","))
}

func managedRoleSelectData(role snowflake.ID) string {
	return fmt.Sprintf(`"values":[%q],"resolved":{"roles":{%q:{"id":%q,"name":"r","permissions":"0","managed":true}}}`,
		role.String(), role.String(), role.String())
}

func channelSelectData(channels ...snowflake.ID) string {
	values, resolved := make([]string, 0, len(channels)), make([]string, 0, len(channels))
	for _, c := range channels {
		values = append(values, fmt.Sprintf("%q", c.String()))
		resolved = append(resolved, fmt.Sprintf(`%q:{"id":%q,"name":"voice","type":2,"permissions":"0","guild_id":%q}`, c.String(), c.String(), testGuildID.String()))
	}
	return fmt.Sprintf(`"values":[%s],"resolved":{"channels":{%s}}`, strings.Join(values, ","), strings.Join(resolved, ","))
}

func messageContent(t *testing.T, r interactionResponse) string {
	t.Helper()
	switch d := r.data.(type) {
	case discord.MessageCreate:
		return d.Content
	case discord.MessageUpdate:
		if d.Content == nil {
			return ""
		}
		return *d.Content
	default:
		t.Fatalf("response data is %T, want a message", r.data)
		return ""
	}
}

func wantEphemeral(t *testing.T, r interactionResponse, want string) {
	t.Helper()
	msg, ok := r.data.(discord.MessageCreate)
	if !ok {
		t.Fatalf("response data is %T, want MessageCreate", r.data)
	}
	if msg.Flags&discord.MessageFlagEphemeral == 0 {
		t.Errorf("response is not ephemeral: %q", msg.Content)
	}
	if msg.Content != want {
		t.Errorf("content = %q, want %q", msg.Content, want)
	}
}

// mainMenuStart is how the setup main menu begins when no guild name is set:
// its first status line, in the localizer's language.
func mainMenuStart(l *i18n.Localizer) string {
	return "**" + l.T("status.capture_role") + ":**"
}

func wantUpdate(t *testing.T, r interactionResponse, prefix string) discord.MessageUpdate {
	t.Helper()
	if r.typ != discord.InteractionResponseTypeUpdateMessage {
		t.Fatalf("response type = %v, want update message (content %q)", r.typ, messageContent(t, r))
	}
	upd := r.data.(discord.MessageUpdate)
	if upd.Content == nil || !strings.HasPrefix(*upd.Content, prefix) {
		t.Errorf("updated content = %v, want prefix %q", upd.Content, prefix)
	}
	return upd
}

func activeStatus(snowflake.ID) guild.Status {
	st := guild.NewStatus(testGuildID, 0)
	st.Session = &guild.Session{}
	return *st
}

func statusWithSpeakers(n int, enabled bool) func(snowflake.ID) guild.Status {
	return func(snowflake.ID) guild.Status {
		st := guild.NewStatus(testGuildID, 0)
		for i := range n {
			id := speakerA + snowflake.ID(i)
			st.Speakers[id] = &guild.Speaker{ID: id, Username: fmt.Sprintf("speaker-%d", i), Enabled: enabled}
		}
		return *st
	}
}

func TestCommandsOutsideAGuildAreRejected(t *testing.T) {
	t.Parallel()
	h := newInteractionHarness(t, &fakeManager{})
	want := en.T("err.guild_only")

	for name, payload := range map[string]string{
		"slash command": slashPayload(dmUserJSON, "status"),
		"button":        componentPayload(dmUserJSON, "/roles/menu", componentBtn, ""),
		"select menu":   componentPayload(dmUserJSON, "/setup/bind-role", componentRole, roleSelectData(selectedRole)),
	} {
		t.Run(name, func(t *testing.T) {
			wantEphemeral(t, h.dispatch(payload), want)
		})
	}
}

func TestCommandPermissions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		command, perms string
		denied         string
	}{
		{"setup", permManage, "err.need_admin"},
		{"setup", permAdmin, ""},
		{"start", permNone, "err.need_manager"},
		{"start", permManage, ""},
		{"stop", permNone, "err.need_manager"},
		{"status", permNone, ""},
		{"status", permManage, ""},
	}
	for _, tt := range tests {
		t.Run(tt.command+"/"+tt.perms, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, &fakeManager{})
			resp := h.dispatch(slashPayload(memberJSON(tt.perms), tt.command))
			got := messageContent(t, resp)
			if tt.denied != "" {
				wantEphemeral(t, resp, en.T(tt.denied))
				return
			}
			if got == en.T("err.need_admin") || got == en.T("err.need_manager") {
				t.Errorf("authorized member was denied: %q", got)
			}
			if resp.typ == discord.InteractionResponseTypeDeferredCreateMessage {
				h.followUp()
			}
		})
	}
}

func TestStatusButton(t *testing.T) {
	t.Parallel()
	const statusButtonID = "/status/show"
	m := func(callerOnly bool) *fakeManager {
		f := &fakeManager{statusFn: statusWithSpeakers(2, true)}
		if callerOnly {
			f.hasCallerRoleFn = func(snowflake.ID, []snowflake.ID) bool { return true }
		}
		return f
	}

	// Each click used to post another ephemeral message, so repeated clicks
	// piled up copies of the status; it now redraws the message it sits on.
	t.Run("redraws the message it sits on instead of posting another", func(t *testing.T) {
		f := m(false)
		h := newInteractionHarness(t, f)
		upd := wantUpdate(t, h.dispatch(componentPayload(memberJSON(permManage), statusButtonID, componentBtn, "")), "")
		if want := f.GetStatus(testGuildID).Render(en); *upd.Content != want {
			t.Errorf("content = %q, want %q", *upd.Content, want)
		}
		if upd.Components == nil || !componentsHaveLabel(*upd.Components, en.T("btn.status")) {
			t.Error("redrawn status lost its status button, so it can no longer be refreshed")
		}
	})
	t.Run("anyone may refresh it", func(t *testing.T) {
		for _, callerRole := range []bool{true, false} {
			h := newInteractionHarness(t, m(callerRole))
			upd := wantUpdate(t, h.dispatch(componentPayload(memberJSON(permNone), statusButtonID, componentBtn, "")), "")
			if !componentsHaveLabel(*upd.Components, en.T("btn.status")) {
				t.Errorf("caller role %v: refreshed status lost its status button", callerRole)
			}
		}
	})
	t.Run("start reply carries the button", func(t *testing.T) {
		h := newInteractionHarness(t, m(false))
		h.dispatch(slashPayload(memberJSON(permManage), "start"))
		h.followUp()
		if got, want := <-h.buttons, []string{statusButtonID, stopButtonID}; !slices.Equal(got, want) {
			t.Errorf("start reply buttons = %v, want %v", got, want)
		}
	})
	t.Run("a guest's join reply carries it too", func(t *testing.T) {
		h := newInteractionHarness(t, m(false))
		h.dispatch(slashPayload(memberJSON(permManage), "start", stringOption("code", "CODE2345")))
		if got := h.followUp(); !strings.HasPrefix(got, en.T("raid.joined", "Code", "CODE2345", "Mode", guild.RaidModeAllyListener.Pretty(en))) {
			t.Fatalf("follow-up = %q, want the join reply", got)
		}
		if got, want := <-h.buttons, []string{statusButtonID, stopButtonID}; !slices.Equal(got, want) {
			t.Errorf("join reply buttons = %v, want %v", got, want)
		}
	})
}

const stopButtonID = "/status/stop"

func TestStopButton(t *testing.T) {
	t.Parallel()
	always := func(snowflake.ID) bool { return true }
	callerOnly := func(snowflake.ID, []snowflake.ID) bool { return true }

	t.Run("a manager stops the raid and the message says so", func(t *testing.T) {
		var stops atomic.Int32
		h := newInteractionHarness(t, &fakeManager{hasActiveFn: always, stopFn: func() error { stops.Add(1); return nil }})
		resp := h.dispatch(componentPayload(memberJSON(permManage), stopButtonID, componentBtn, ""))
		if resp.typ != discord.InteractionResponseTypeDeferredUpdateMessage {
			t.Fatalf("response type = %v, want deferred update", resp.typ)
		}
		if got := h.followUp(); got != en.T("raid.stopped") {
			t.Errorf("message = %q, want %q", got, en.T("raid.stopped"))
		}
		if got := <-h.buttons; len(got) != 0 {
			t.Errorf("stopped message still carries buttons %v", got)
		}
		if n := stops.Load(); n != 1 {
			t.Errorf("StopVoiceRaid called %d times, want 1", n)
		}
	})
	t.Run("nothing to stop", func(t *testing.T) {
		h := newInteractionHarness(t, &fakeManager{stopFn: func() error { return manager.ErrNoActiveSession }})
		h.dispatch(componentPayload(memberJSON(permManage), stopButtonID, componentBtn, ""))
		if got := h.followUp(); got != en.T("raid.none_active") {
			t.Errorf("message = %q, want %q", got, en.T("raid.none_active"))
		}
	})
	t.Run("the capture role cannot stop", func(t *testing.T) {
		var stops atomic.Int32
		h := newInteractionHarness(t, &fakeManager{hasActiveFn: always, hasCallerRoleFn: callerOnly, stopFn: func() error { stops.Add(1); return nil }})
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permNone), stopButtonID, componentBtn, "")), en.T("err.need_manager"))
		if n := stops.Load(); n != 0 {
			t.Errorf("non-manager stopped the raid %d times", n)
		}
	})
	t.Run("status offers it to managers during a raid only", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			m      *fakeManager
			member string
			want   bool
		}{
			{"manager during a raid", &fakeManager{hasActiveFn: always, statusFn: activeStatus}, permManage, true},
			{"manager with no raid", &fakeManager{statusFn: statusWithSpeakers(1, true)}, permManage, false},
			{"capture role during a raid", &fakeManager{hasActiveFn: always, statusFn: activeStatus, hasCallerRoleFn: callerOnly}, permNone, false},
		} {
			h := newInteractionHarness(t, tt.m)
			got := componentsHaveLabel(messageComponents(t, h.dispatch(slashPayload(memberJSON(tt.member), "status"))), en.T("btn.stop"))
			if got != tt.want {
				t.Errorf("%s: stop offered = %v, want %v", tt.name, got, tt.want)
			}
		}
	})
}

func TestStartReplyCountsJoinedSpeakers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		missing []manager.ChannelAccessWarning
		want    string
	}{
		{"every ready speaker tried", nil, en.T("raid.speakers_joined", "Joined", 2, "Count", 3)},
		// A speaker whose bound channel is gone is listed as skipped and never
		// tried, so it must not count towards the total.
		{"missing channel left out of the total", []manager.ChannelAccessWarning{{BotID: speakerA + 2, ChannelID: boundChannel}},
			en.T("raid.speakers_joined", "Joined", 2, "Count", 2)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var started atomic.Bool
			m := &fakeManager{
				missingFn: func() []manager.ChannelAccessWarning { return tt.missing },
				startFn: func(guild.RaidMode) (ally.Code, error) {
					started.Store(true)
					return "", nil
				},
				statusFn: func(g snowflake.ID) guild.Status {
					st := statusWithSpeakers(3, true)(g)
					for id := range st.Speakers {
						st.BoundChannels[id] = boundChannel
					}
					if started.Load() {
						st.Session = &guild.Session{Speakers: []guild.Speaker{{ID: speakerA}, {ID: speakerA + 1}}}
					}
					return st
				},
			}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start"))
			if got := h.followUp(); !strings.Contains(got, tt.want) {
				t.Errorf("start reply = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

// The reply names the mode the raid actually runs in, which is the server's
// default from /setup when /start names none.
func TestStartReplyNamesTheRunningMode(t *testing.T) {
	t.Parallel()
	const running = guild.RaidModeOneManyGuildCaller
	var started atomic.Bool
	m := &fakeManager{
		startFn: func(guild.RaidMode) (ally.Code, error) {
			started.Store(true)
			return "", nil
		},
		statusFn: func(g snowflake.ID) guild.Status {
			st := statusWithSpeakers(1, true)(g)
			if started.Load() {
				st.Session = &guild.Session{Mode: running}
			}
			return st
		},
	}
	h := newInteractionHarness(t, m)
	h.dispatch(slashPayload(memberJSON(permManage), "start"))
	want := "**" + en.T("status.raid_mode") + ":** " + running.Pretty(en)
	if got := h.followUp(); !strings.Contains(got, want) {
		t.Errorf("start reply = %q, want it to contain %q", got, want)
	}
}

func TestSetupCommand(t *testing.T) {
	t.Parallel()
	t.Run("opens the main menu once a raid can start", func(t *testing.T) {
		ready := newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1)
		h := newInteractionHarness(t, ready.manager())
		resp := h.dispatch(slashPayload(memberJSON(permAdmin), "setup"))
		msg := resp.data.(discord.MessageCreate)
		if !strings.HasPrefix(msg.Content, mainMenuStart(en)) || len(msg.Components) == 0 {
			t.Errorf("setup message = %q with %d components, want the main menu", msg.Content, len(msg.Components))
		}
		if msg.Flags&discord.MessageFlagEphemeral == 0 {
			t.Error("setup menu must be ephemeral")
		}
	})
	t.Run("blocked during a raid", func(t *testing.T) {
		h := newInteractionHarness(t, &fakeManager{hasActiveFn: func(snowflake.ID) bool { return true }})
		wantEphemeral(t, h.dispatch(slashPayload(memberJSON(permAdmin), "setup")), en.T("setup.blocked_active_raid"))
	})
}

func TestSpeakersPageOnGuildNotYetSeeded(t *testing.T) {
	t.Parallel()
	var seeded atomic.Bool
	m := &fakeManager{
		ensureReadyFn: func(snowflake.ID) { seeded.Store(true) },
		statusFn: func(g snowflake.ID) guild.Status {
			if !seeded.Load() {
				return *guild.NewStatus(g, 0)
			}
			return statusWithSpeakers(2, true)(g)
		},
	}
	h := newInteractionHarness(t, m)

	resp := h.dispatch(componentPayload(memberJSON(permAdmin), "/speakers/page/0", componentBtn, ""))

	upd := wantUpdate(t, resp, "")
	components, err := json.Marshal(upd.Components)
	if err != nil {
		t.Fatalf("marshal components: %v", err)
	}
	if want := fmt.Sprintf("/speakers/toggle/%s/0", speakerA); !strings.Contains(string(components), want) {
		t.Errorf("speakers page lists no toggle %q while the guild is still being seeded after a restart: %s", want, components)
	}
}

func TestStatusCommandRendersGuildStatus(t *testing.T) {
	t.Parallel()
	m := &fakeManager{statusFn: statusWithSpeakers(2, true)}
	h := newInteractionHarness(t, m)
	wantEphemeral(t, h.dispatch(slashPayload(memberJSON(permManage), "status")), m.GetStatus(testGuildID).Render(en))
}

func TestResetAllyCodeButton(t *testing.T) {
	t.Parallel()
	t.Run("refreshes the setup menu with the new code at the bottom", func(t *testing.T) {
		h := newInteractionHarness(t, &fakeManager{statusFn: func(g snowflake.ID) guild.Status {
			st := guild.NewStatus(g, 0)
			st.AllyCode = "NEWCODE1"
			return *st
		}})
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), "/setup/reset-ally-code", componentBtn, ""))
		upd := wantUpdate(t, resp, mainMenuStart(en))
		notice := en.T("setup.ally_code_reset")
		if !strings.HasSuffix(*upd.Content, notice) {
			t.Errorf("menu should end with the reset notice %q, got %q", notice, *upd.Content)
		}
		if n := strings.Count(*upd.Content, "NEWCODE1"); n != 1 {
			t.Errorf("new code appears %d times in the menu, want once:\n%s", n, *upd.Content)
		}
		if upd.Components == nil || len(*upd.Components) == 0 {
			t.Error("the setup menu must keep its components so the next click works")
		}
	})
	t.Run("blocked during a raid", func(t *testing.T) {
		h := newInteractionHarness(t, &fakeManager{hasActiveFn: func(snowflake.ID) bool { return true }})
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), "/setup/reset-ally-code", componentBtn, ""))
		wantEphemeral(t, resp, en.T("setup.blocked_active_raid"))
	})
}

func TestStartCommandMapsModeAndCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mode, code string
		want       guild.RaidMode
	}{
		{"", "", guild.RaidModeOneCaller},
		{callerModeOne, "", guild.RaidModeOneCaller},
		{callerModeMany, "", guild.RaidModeGuildCaller},
		{callerModeOneMany, "", guild.RaidModeOneManyGuildCaller},
		{"", "CODE2345", guild.RaidModeAllyListener},
		{callerModeMany, "CODE2345", guild.RaidModeAllyCaller},
		{callerModeOneMany, "CODE2345", guild.RaidModeOneManyAllyCaller},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("mode=%q code=%q", tt.mode, tt.code), func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{}
			h := newInteractionHarness(t, m)
			var opts []string
			if tt.mode != "" {
				opts = append(opts, stringOption("mode", tt.mode))
			}
			if tt.code != "" {
				opts = append(opts, stringOption("code", tt.code))
			}

			resp := h.dispatch(slashPayload(memberJSON(permManage), "start", opts...))
			if resp.typ != discord.InteractionResponseTypeDeferredCreateMessage {
				t.Fatalf("response type = %v, want deferred", resp.typ)
			}
			msg := h.followUp()

			m.mu.Lock()
			defer m.mu.Unlock()
			if tt.code == "" {
				if len(m.startModes) != 1 || m.startModes[0] != tt.want {
					t.Errorf("StartVoiceRaid modes = %v, want [%v]", m.startModes, tt.want)
				}
				if msg != en.T("raid.started") {
					t.Errorf("follow-up = %q, want started", msg)
				}
				return
			}
			if len(m.joinCodes) != 1 || m.joinCodes[0] != ally.Code(tt.code) {
				t.Errorf("JoinSession codes = %v, want [%s]", m.joinCodes, tt.code)
			}
			if want := en.T("raid.joined", "Code", tt.code, "Mode", tt.want.Pretty(en)); msg != want {
				t.Errorf("follow-up = %q, want %q", msg, want)
			}
		})
	}
}

func TestStartCommandFollowUps(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	warning := []manager.ChannelAccessWarning{{BotID: speakerA, ChannelID: boundChannel}}
	withCode := []string{stringOption("code", "CODE2345")}
	_, unknownCode := ally.NewManager().Join("CODE2345", 701)

	tests := []struct {
		name    string
		m       *fakeManager
		opts    []string
		want    string
		started bool
		guide   bool // a refusal fixed by setup links the guide
	}{
		{name: "relay code", m: &fakeManager{startFn: func(guild.RaidMode) (ally.Code, error) { return "ABCD2345", nil }},
			want: en.T("raid.started_with_code", "Code", "ABCD2345"), started: true},
		{name: "deafen unavailable", m: &fakeManager{deafenReadiness: manager.DeafenReadiness{OutrankedBy: []snowflake.ID{1}}},
			want: en.T("raid.started") + "\n\n" + en.T("raid.deafen_unavailable"), started: true},
		{name: "skipped speakers", m: &fakeManager{missingFn: func() []manager.ChannelAccessWarning { return warning }},
			want: en.T("raid.started") + formatSkippedSpeakers(en, warning), started: true},
		{name: "access blocked", m: &fakeManager{accessFn: func() []manager.ChannelAccessWarning { return warning }},
			want: en.T("raid.start_blocked_permissions") + formatAccessWarnings(en, warning), guide: true},
		{name: "no bound speakers", m: &fakeManager{startFn: failStart(manager.ErrNoBoundSpeakers)}, want: en.T("raid.no_bound_speakers"), started: true, guide: true},
		{name: "session exists", m: &fakeManager{startFn: failStart(manager.ErrSessionExists)}, want: en.T("raid.already_active"), started: true},
		{name: "no owner channel", m: &fakeManager{startFn: failStart(manager.ErrNoOwnerChannel)}, want: en.T("raid.no_owner_channel"), started: true, guide: true},
		{name: "no caller role", m: &fakeManager{startFn: failStart(manager.ErrNoCallerRole)}, want: en.T("raid.no_caller_role"), started: true, guide: true},
		{name: "no deafen permission", m: &fakeManager{startFn: failStart(manager.ErrNoDeafenPermission)}, want: en.T("raid.no_deafen_permission"), started: true, guide: true},
		{name: "other error", m: &fakeManager{startFn: failStart(boom)}, want: en.T("raid.start_failed"), started: true},
		{name: "stopped while starting", m: &fakeManager{startFn: failStart(fmt.Errorf("join speakers: %w", context.Canceled))}, want: en.T("raid.stopped"), started: true},

		{name: "join access blocked", opts: withCode, m: &fakeManager{accessFn: func() []manager.ChannelAccessWarning { return warning }},
			want: en.T("raid.join_blocked_permissions") + formatAccessWarnings(en, warning), guide: true},
		{name: "join no bound speakers", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrNoBoundSpeakers)}, want: en.T("raid.no_bound_speakers"), started: true, guide: true},
		{name: "join no caller role", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrNoCallerRole)}, want: en.T("raid.no_caller_role"), started: true, guide: true},
		{name: "join no deafen permission", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrNoDeafenPermission)}, want: en.T("raid.no_deafen_permission"), started: true, guide: true},
		{name: "join no owner channel", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrNoOwnerChannel)}, want: en.T("raid.no_owner_channel"), started: true, guide: true},
		{name: "join session exists", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrSessionExists)}, want: en.T("raid.already_active"), started: true},
		{name: "join locked out", opts: withCode, m: &fakeManager{joinFn: failJoin(manager.ErrJoinLockedOut)}, want: en.T("raid.join_locked_out"), started: true},
		{name: "join code with no running raid", opts: withCode, m: &fakeManager{joinFn: failJoin(unknownCode)}, want: en.T("raid.join_no_session", "Code", "CODE2345"), started: true},
		{name: "join other error", opts: withCode, m: &fakeManager{joinFn: failJoin(boom)}, want: en.T("raid.join_failed", "Code", "CODE2345"), started: true},
		{name: "idle stop", m: &fakeManager{idleTimeout: 5 * time.Minute},
			want: en.T("raid.started") + "\n\n" + en.T("raid.idle_stop", "Count", 5), started: true},
		{name: "idle stop off", m: &fakeManager{idleTimeout: 0}, want: en.T("raid.started"), started: true},
		{name: "idle stop in part minutes", m: &fakeManager{idleTimeout: 90 * time.Second},
			want: en.T("raid.started") + "\n\n" + en.T("raid.idle_stop", "Count", 2), started: true},
		{name: "join idle stop", opts: withCode, m: &fakeManager{idleTimeout: 5 * time.Minute},
			want: en.T("raid.joined", "Code", "CODE2345", "Mode", guild.RaidModeAllyListener.Pretty(en)) + "\n\n" + en.T("raid.idle_stop", "Count", 5), started: true},
		{name: "join stopped while starting", opts: withCode, m: &fakeManager{joinFn: failJoin(fmt.Errorf("join session: %w", context.Canceled))}, want: en.T("raid.stopped"), started: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, tt.m)
			h.dispatch(slashPayload(memberJSON(permManage), "start", tt.opts...))
			if got := h.followUp(); got != tt.want {
				t.Errorf("follow-up = %q, want %q", got, tt.want)
			}
			if got := slices.Contains(<-h.buttons, guideID); got != tt.guide {
				t.Errorf("guide link offered = %v, want %v", got, tt.guide)
			}
			tt.m.mu.Lock()
			defer tt.m.mu.Unlock()
			if attempted := len(tt.m.startModes)+len(tt.m.joinCodes) > 0; attempted != tt.started {
				t.Errorf("raid attempted = %v, want %v", attempted, tt.started)
			}
		})
	}
}

// permAdminManage is what Discord sends for an administrator: computed
// permissions, with every bit set, not the Administrator bit alone.
const permAdminManage = "40"

func TestNoCallerRoleRefusalOffersTheRole(t *testing.T) {
	t.Parallel()
	refusals := map[string]struct {
		m    func() *fakeManager
		opts []string
	}{
		// The wizard covers a server with no role; this is a role deleted after the check.
		"start": {func() *fakeManager {
			m := newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1).manager()
			m.startFn = failStart(manager.ErrNoCallerRole)
			return m
		}, nil},
		"join": {func() *fakeManager { return &fakeManager{joinFn: failJoin(manager.ErrNoCallerRole)} },
			[]string{stringOption("code", "CODE2345")}},
	}
	for name, r := range refusals {
		t.Run(name+"/admin gets a role select", func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, r.m())
			h.dispatch(slashPayload(memberJSON(permAdminManage), "start", r.opts...))
			if got, want := h.followUp(), en.T("raid.no_caller_role_pick"); got != want {
				t.Errorf("follow-up = %q, want %q", got, want)
			}
			if got, want := <-h.buttons, []string{refusalRoleMenuID, guideID}; !slices.Equal(got, want) {
				t.Errorf("refusal components = %v, want %v", got, want)
			}
		})
		t.Run(name+"/manager keeps the setup hint", func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, r.m())
			h.dispatch(slashPayload(memberJSON(permManage), "start", r.opts...))
			if got, want := h.followUp(), en.T("raid.no_caller_role"); got != want {
				t.Errorf("follow-up = %q, want %q", got, want)
			}
			if got, want := <-h.buttons, []string{guideID}; !slices.Equal(got, want) {
				t.Errorf("refusal components = %v, want only the guide %v", got, want)
			}
		})
	}

	t.Run("picking a role binds it and says to start again", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{}
		h := newInteractionHarness(t, m)
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), refusalRoleMenuID, componentRole, roleSelectData(selectedRole)))
		upd := wantUpdate(t, resp, en.T("raid.caller_role_bound", "Role", "<@&"+selectedRole.String()+">"))
		if upd.Components == nil || len(*upd.Components) != 0 {
			t.Errorf("bound reply still carries components: %v", upd.Components)
		}
		want := bindCall{"bind-role", "caller", selectedRole.String()}
		if len(m.bindings) != 1 || m.bindings[0] != want {
			t.Errorf("bindings = %v, want [%v]", m.bindings, want)
		}
	})
}

// Joining with a relay code bypasses the setup wizard, so the refusal itself
// carries the fix.
func TestNoBoundSpeakersRefusalOffersTheFix(t *testing.T) {
	t.Parallel()
	const invitable snowflake.ID = 601
	withSpeaker := func(snowflake.ID) guild.Status {
		st := guild.NewStatus(testGuildID, 0)
		st.Speakers[speakerA] = &guild.Speaker{}
		return *st
	}
	nextSpeaker := func() (snowflake.ID, bool) { return invitable, true }
	tests := []struct {
		name    string
		perms   string
		status  func(snowflake.ID) guild.Status
		next    func() (snowflake.ID, bool)
		want    string
		buttons []string
	}{
		{"admin, no speaker in the server", permAdminManage, nil, nextSpeaker,
			en.T("raid.no_speakers_invite"), []string{linkID(installURL(invitable, testGuildID)), guideID}},
		{"admin, speakers not bound", permAdminManage, withSpeaker, nextSpeaker,
			en.T("raid.no_bound_speakers"), []string{"/speakers/page/0", guideID}},
		{"admin, no speaker left to invite", permAdminManage, nil, nil,
			en.T("raid.no_bound_speakers"), []string{guideID}},
		{"manager cannot run setup", permManage, nil, nextSpeaker,
			en.T("raid.no_bound_speakers"), []string{guideID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, &fakeManager{
				joinFn:        failJoin(manager.ErrNoBoundSpeakers),
				statusFn:      tt.status,
				nextSpeakerFn: tt.next,
			})
			h.dispatch(slashPayload(memberJSON(tt.perms), "start", stringOption("code", "CODE2345")))
			if got := h.followUp(); got != tt.want {
				t.Errorf("follow-up = %q, want %q", got, tt.want)
			}
			if got := <-h.buttons; !slices.Equal(got, tt.buttons) {
				t.Errorf("refusal components = %v, want %v", got, tt.buttons)
			}
		})
	}
}

func TestNoOwnerChannelRefusalContinuesInTheWizard(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		perms   string
		buttons []string
	}{
		{"admin", permAdminManage, []string{wizardRefreshID, guideID}},
		{"manager", permManage, []string{guideID}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The wizard covers a server with no owner channel; this is a channel
			// deleted after the check.
			m := newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1).manager()
			m.startFn = failStart(manager.ErrNoOwnerChannel)
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(tt.perms), "start"))
			if got, want := h.followUp(), en.T("raid.no_owner_channel"); got != want {
				t.Errorf("follow-up = %q, want %q", got, want)
			}
			if got := <-h.buttons; !slices.Equal(got, tt.buttons) {
				t.Errorf("refusal components = %v, want %v", got, tt.buttons)
			}
		})
	}
	t.Run("the button opens the wizard on the refusal", func(t *testing.T) {
		t.Parallel()
		h := newInteractionHarness(t, newWizardServer().withRole().manager())
		wantUpdate(t, h.dispatch(componentPayload(memberJSON(permAdmin), wizardRefreshID, componentBtn, "")), wizardHeader(2))
	})
}

func TestGuideLinkFollowsConfiguration(t *testing.T) {
	t.Parallel()
	const custom = "https://example.org/our-guide"
	for _, tt := range []struct {
		name    string
		url     string
		buttons []string
	}{
		{"own guide", custom, []string{linkID(custom)}},
		{"no guide", "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, &fakeManager{startFn: failStart(manager.ErrNoDeafenPermission)})
			h.handlers.SetAboutURL(tt.url)
			h.dispatch(slashPayload(memberJSON(permManage), "start"))
			if got, want := h.followUp(), en.T("raid.no_deafen_permission"); got != want {
				t.Errorf("follow-up = %q, want %q", got, want)
			}
			if got := <-h.buttons; !slices.Equal(got, tt.buttons) {
				t.Errorf("refusal components = %v, want %v", got, tt.buttons)
			}
		})
	}
}

func failStart(err error) func(guild.RaidMode) (ally.Code, error) {
	return func(guild.RaidMode) (ally.Code, error) { return "", err }
}

func failJoin(err error) func(guild.RaidMode, ally.Code) (guild.RaidMode, error) {
	return func(guild.RaidMode, ally.Code) (guild.RaidMode, error) { return "", err }
}

func TestStartCommandWhileRaidActive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m := &fakeManager{statusFn: activeStatus}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(slashPayload(memberJSON(permManage), "start")), en.T("raid.already_active"))
		h.noFollowUp()
		if len(m.startModes) != 0 {
			t.Errorf("StartVoiceRaid called %d times, want 0", len(m.startModes))
		}
	})
}

func TestStopCommandFollowUps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"stopped", nil, en.T("raid.stopped")},
		{"none active", manager.ErrNoActiveSession, en.T("raid.none_active")},
		{"failed", errors.New("boom"), en.T("raid.stop_failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, &fakeManager{stopFn: func() error { return tt.err }})
			resp := h.dispatch(slashPayload(memberJSON(permManage), "stop"))
			if resp.typ != discord.InteractionResponseTypeDeferredCreateMessage {
				t.Fatalf("response type = %v, want deferred", resp.typ)
			}
			if got := h.followUp(); got != tt.want {
				t.Errorf("follow-up = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSetupNavigation(t *testing.T) {
	t.Parallel()
	h := newInteractionHarness(t, &fakeManager{statusFn: statusWithSpeakers(1, true)})
	who := memberJSON(permAdmin)

	wantUpdate(t, h.dispatch(componentPayload(who, "/roles/menu", componentBtn, "")), en.T("setup.roles_title"))
	wantUpdate(t, h.dispatch(componentPayload(who, "/speakers/menu", componentBtn, "")), mainMenuStart(en))
	wantUpdate(t, h.dispatch(componentPayload(who, "/speakers/page/0", componentBtn, "")),
		en.T("setup.speakers_title", "Page", 1, "Total", 1))
	// A malformed page falls back to the first page instead of failing.
	wantUpdate(t, h.dispatch(componentPayload(who, "/speakers/page/x", componentBtn, "")),
		en.T("setup.speakers_title", "Page", 1, "Total", 1))
}

func TestRoleMenuBindings(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	tests := []struct {
		name, customID, data string
		want                 bindCall
	}{
		{"bind caller", "/setup/bind-role", roleSelectData(selectedRole), bindCall{"bind-role", "caller", selectedRole.String()}},
		{"unbind caller", "/setup/bind-role", roleSelectData(), bindCall{"unbind-role", "caller", ""}},
		{"bind manager", "/setup/bind-manager-role", roleSelectData(selectedRole), bindCall{"bind-role", "manager", selectedRole.String()}},
		{"unbind manager", "/setup/bind-manager-role", roleSelectData(), bindCall{"unbind-role", "manager", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{}
			h := newInteractionHarness(t, m)
			wantUpdate(t, h.dispatch(componentPayload(who, tt.customID, componentRole, tt.data)), en.T("setup.roles_title"))
			if len(m.bindings) != 1 || m.bindings[0] != tt.want {
				t.Errorf("bindings = %v, want [%v]", m.bindings, tt.want)
			}
		})
	}
}

const internalDetail = "rest: channel 12345 https://discord.example/api body={secret}"

func TestFailureRepliesDoNotExposeErrorText(t *testing.T) {
	t.Parallel()
	leak := errors.New(internalDetail)
	followUps := []struct {
		name    string
		m       *fakeManager
		payload string
	}{
		{"start", &fakeManager{startFn: failStart(leak)}, slashPayload(memberJSON(permManage), "start")},
		{"join", &fakeManager{joinFn: failJoin(leak)}, slashPayload(memberJSON(permManage), "start", stringOption("code", "CODE2345"))},
		{"stop", &fakeManager{stopFn: func() error { return leak }}, slashPayload(memberJSON(permManage), "stop")},
	}
	for _, tt := range followUps {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, tt.m)
			h.dispatch(tt.payload)
			if got := h.followUp(); strings.Contains(got, "12345") || strings.Contains(got, "secret") {
				t.Errorf("follow-up exposes the error text: %q", got)
			}
		})
	}
	t.Run("toggle speaker", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{
			statusFn: statusWithSpeakers(1, true),
			toggleFn: func(snowflake.ID, bool) error { return leak },
		}
		h := newInteractionHarness(t, m)
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), fmt.Sprintf("/speakers/toggle/%s/0", speakerA), componentBtn, ""))
		if got := messageContent(t, resp); strings.Contains(got, "12345") || strings.Contains(got, "secret") {
			t.Errorf("reply exposes the error text: %q", got)
		}
	})
}

func TestChannelsCannotBeBoundDuringRaid(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	routes := map[string]string{
		"speaker channel": componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA), componentChan, channelSelectData(boundChannel)),
		"speaker unbind":  componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA), componentChan, channelSelectData()),
		"owner channel":   componentPayload(who, "/owner/bind-channel", componentChan, channelSelectData(boundChannel)),
		"owner unbind":    componentPayload(who, "/owner/bind-channel", componentChan, channelSelectData()),
	}
	for name, payload := range routes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{
				statusFn:    statusWithSpeakers(1, true),
				hasActiveFn: func(snowflake.ID) bool { return true },
			}
			h := newInteractionHarness(t, m)
			wantEphemeral(t, h.dispatch(payload), en.T("setup.blocked_active_raid"))
			if len(m.bindings) != 0 {
				t.Errorf("bindings = %v, want none", m.bindings)
			}
		})
	}
}

func TestCallerRoleCannotChangeDuringRaid(t *testing.T) {
	t.Parallel()
	m := &fakeManager{hasActiveFn: func(snowflake.ID) bool { return true }}
	h := newInteractionHarness(t, m)
	for _, customID := range []string{"/setup/bind-role", refusalRoleMenuID, wizardRoleID} {
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), customID, componentRole, roleSelectData(selectedRole)))
		wantEphemeral(t, resp, en.T("setup.blocked_active_raid"))
	}
	if len(m.bindings) != 0 {
		t.Errorf("bindings = %v, want none", m.bindings)
	}
}

func TestSelectMenusRejectUnexpectedDataType(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	textData := `"values":["x"]`
	channelData := channelSelectData(boundChannel)
	for name, payload := range map[string]string{
		"role menu":      componentPayload(who, "/setup/bind-role", componentText, textData),
		"refusal role":   componentPayload(who, refusalRoleMenuID, componentText, textData),
		"wizard role":    componentPayload(who, wizardRoleID, componentText, textData),
		"wizard owner":   componentPayload(who, wizardOwnerChannelID, componentText, textData),
		"wizard speaker": componentPayload(who, wizardSpeakerChannelID(speakerA), componentText, textData),
		"locale":         componentPayload(who, "/setup/locale", componentChan, channelData),
		"owner channel":  componentPayload(who, "/owner/bind-channel", componentText, textData),
		"speaker":        componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA), componentText, textData),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{}
			h := newInteractionHarness(t, m)
			wantEphemeral(t, h.dispatch(payload), en.T("err.unexpected_data_type"))
			if len(m.bindings) != 0 {
				t.Errorf("bindings = %v, want none", m.bindings)
			}
		})
	}
}

func TestLocaleMenuRedrawsInNewLocale(t *testing.T) {
	t.Parallel()
	m := &fakeManager{}
	h := newInteractionHarness(t, m)
	who := memberJSON(permAdmin)
	de := i18n.MustBundle().For("de", discord.LocaleEnglishUS)

	wantUpdate(t, h.dispatch(componentPayload(who, "/setup/locale", componentText, `"values":["de"]`)), mainMenuStart(de))
	wantUpdate(t, h.dispatch(componentPayload(who, "/setup/locale", componentText, fmt.Sprintf(`"values":[%q]`, localeAutoValue))), mainMenuStart(en))

	want := []bindCall{{"bind-locale", "", "de"}, {"unbind-locale", "", ""}}
	if fmt.Sprint(m.bindings) != fmt.Sprint(want) {
		t.Errorf("bindings = %v, want %v", m.bindings, want)
	}
}

func TestChannelMenuBindings(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	speakerPath := fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA)
	speakersTitle := en.T("setup.speakers_title", "Page", 1, "Total", 1)
	tests := []struct {
		name, customID, data, title string
		want                        bindCall
	}{
		{"bind owner", "/owner/bind-channel", channelSelectData(boundChannel), mainMenuStart(en),
			bindCall{"bind-channel", fakeOwnerBotID.String(), boundChannel.String()}},
		{"unbind owner", "/owner/bind-channel", channelSelectData(), mainMenuStart(en),
			bindCall{"unbind-channel", fakeOwnerBotID.String(), ""}},
		{"bind speaker", speakerPath, channelSelectData(boundChannel), speakersTitle,
			bindCall{"bind-channel", speakerA.String(), boundChannel.String()}},
		{"unbind speaker", speakerPath, channelSelectData(), speakersTitle,
			bindCall{"unbind-channel", speakerA.String(), ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
			h := newInteractionHarness(t, m)
			wantUpdate(t, h.dispatch(componentPayload(who, tt.customID, componentChan, tt.data)), tt.title)
			if len(m.bindings) != 1 || m.bindings[0] != tt.want {
				t.Errorf("bindings = %v, want [%v]", m.bindings, tt.want)
			}
		})
	}
}

func TestChannelMenuBindingRefusedWhenChannelTaken(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	want := en.T("err.channel_taken", "Bot", "<@"+speakerA.String()+">")
	for _, customID := range []string{"/owner/bind-channel", fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA)} {
		m := &fakeManager{statusFn: statusWithSpeakers(1, true), bindErr: &manager.ChannelTakenError{BotID: speakerA}}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(componentPayload(who, customID, componentChan, channelSelectData(boundChannel))), want)
	}
}

func TestSpeakerIDMustParse(t *testing.T) {
	t.Parallel()
	h := newInteractionHarness(t, &fakeManager{})
	who := memberJSON(permAdmin)
	want := en.T("err.invalid_speaker_id")
	wantEphemeral(t, h.dispatch(componentPayload(who, "/speakers/toggle/nope/0", componentBtn, "")), want)
	wantEphemeral(t, h.dispatch(componentPayload(who, "/speakers/bind-channel/nope/0", componentChan, channelSelectData(boundChannel))), want)
}

func TestToggleSpeaker(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	toggle := componentPayload(who, fmt.Sprintf("/speakers/toggle/%s/0", speakerA), componentBtn, "")

	t.Run("flips the enabled state", func(t *testing.T) {
		t.Parallel()
		for _, enabled := range []bool{true, false} {
			m := &fakeManager{statusFn: statusWithSpeakers(1, enabled)}
			h := newInteractionHarness(t, m)
			wantUpdate(t, h.dispatch(toggle), en.T("setup.speakers_title", "Page", 1, "Total", 1))
			if want := (toggleCall{speakerA, !enabled}); len(m.toggleCalls) != 1 || m.toggleCalls[0] != want {
				t.Errorf("toggle calls = %v, want [%v]", m.toggleCalls, want)
			}
		}
	})
	t.Run("unknown speaker", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{statusFn: statusWithSpeakers(0, true)}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(toggle), en.T("err.speaker_not_found"))
		if len(m.toggleCalls) != 0 {
			t.Errorf("toggle calls = %v, want none", m.toggleCalls)
		}
	})
	t.Run("manager refuses", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{
			statusFn: statusWithSpeakers(1, true),
			toggleFn: func(snowflake.ID, bool) error { return errors.New("raid active") },
		}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(toggle), en.T("err.toggle_failed"))
	})
}

func TestAddSpeakerButton(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	add := componentPayload(who, "/speakers/add", componentBtn, "")

	t.Run("pool exhausted", func(t *testing.T) {
		t.Parallel()
		h := newInteractionHarness(t, &fakeManager{})
		wantEphemeral(t, h.dispatch(add), en.T("err.no_more_tokens"))
	})
	t.Run("invites the next bot to this guild", func(t *testing.T) {
		t.Parallel()
		next := snowflake.ID(4242)
		h := newInteractionHarness(t, &fakeManager{nextSpeakerFn: func() (snowflake.ID, bool) { return next, true }})
		upd := wantUpdate(t, h.dispatch(add), en.T("speaker.add_title"))
		invite := (*upd.Components)[0].(discord.ActionRowComponent).Components[0].(discord.ButtonComponent)
		if invite.URL != installURL(next, testGuildID) {
			t.Errorf("invite URL = %q, want %q", invite.URL, installURL(next, testGuildID))
		}
	})
}

func TestSpeakersPagePagination(t *testing.T) {
	t.Parallel()
	navLabels := func(components []discord.LayoutComponent) (labels []string, current string) {
		row := components[len(components)-1].(discord.ActionRowComponent)
		for _, c := range row.Components[1:] {
			b := c.(discord.ButtonComponent)
			labels = append(labels, b.Label)
			if b.Disabled {
				current = b.Label
			}
		}
		return labels, current
	}

	tests := []struct {
		name         string
		speakers     int
		page         int
		wantLabels   []string
		wantCurrent  string
		wantSpeakers int
	}{
		{"no speakers", 0, 0, nil, "", 0},
		{"partial last page", 4, 1, []string{"1-3", "4-4"}, "4-4", 1},
		{"window at start", 15, 0, []string{"1-3", "4-6", "7-9", "10-12"}, "1-3", 3},
		{"window centred", 15, 2, []string{"1-3", "4-6", "7-9", "10-12"}, "7-9", 3},
		{"window clamped at end", 15, 4, []string{"4-6", "7-9", "10-12", "13-15"}, "13-15", 3},
		{"page beyond the end", 4, 9, []string{"1-3", "4-4"}, "4-4", 1},
		{"negative page", 4, -1, []string{"1-3", "4-4"}, "1-3", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := &CommandHandlers{manager: &fakeManager{statusFn: statusWithSpeakers(tt.speakers, true)}}
			content, components := h.buildSpeakersPageMessage(testGuildID, en, tt.page)

			labels, current := navLabels(components)
			if tt.speakers > 0 && (fmt.Sprint(labels) != fmt.Sprint(tt.wantLabels) || current != tt.wantCurrent) {
				t.Errorf("nav = %v (current %q), want %v (current %q)", labels, current, tt.wantLabels, tt.wantCurrent)
			}
			// One toggle row plus one channel menu per speaker on the page, then the nav row.
			wantRows := 1
			if tt.wantSpeakers > 0 {
				wantRows += 1 + tt.wantSpeakers
			}
			if len(components) != wantRows {
				t.Errorf("rows = %d, want %d", len(components), wantRows)
			}
			if tt.speakers == 0 && !strings.Contains(content, en.T("setup.no_speakers")) {
				t.Errorf("content = %q, want the no-speakers notice", content)
			}
		})
	}
}

// Bind Speakers is where a missing speaker is noticed, so it offers Add
// Speaker too, giving up one page button to stay within Discord's five
// buttons a row.
func TestSpeakersPageOffersAddSpeaker(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		speakers int
		page     int
		canAdd   bool
		wantIDs  []string
	}{
		{"no speakers", 0, 0, true, []string{"/speakers/menu", "/speakers/page/0", "/speakers/add"}},
		{"window at start", 15, 0, true, []string{"/speakers/menu", "/speakers/page/0", "/speakers/page/1", "/speakers/page/2", "/speakers/add"}},
		{"window centred", 15, 2, true, []string{"/speakers/menu", "/speakers/page/1", "/speakers/page/2", "/speakers/page/3", "/speakers/add"}},
		{"pool exhausted", 15, 0, false, []string{"/speakers/menu", "/speakers/page/0", "/speakers/page/1", "/speakers/page/2", "/speakers/page/3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{statusFn: statusWithSpeakers(tt.speakers, true)}
			if tt.canAdd {
				m.nextSpeakerFn = func() (snowflake.ID, bool) { return 4242, true }
			}
			_, components := (&CommandHandlers{manager: m}).buildSpeakersPageMessage(testGuildID, en, tt.page)

			var ids []string
			for _, c := range components[len(components)-1].(discord.ActionRowComponent).Components {
				ids = append(ids, c.(discord.ButtonComponent).CustomID)
			}
			if !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("nav row = %v, want %v", ids, tt.wantIDs)
			}
		})
	}
}

func TestSetupComponentsRequireAdministrator(t *testing.T) {
	t.Parallel()
	routes := map[string]string{
		"roles menu":         componentPayload("%s", "/roles/menu", componentBtn, ""),
		"main menu":          componentPayload("%s", "/speakers/menu", componentBtn, ""),
		"speakers page":      componentPayload("%s", "/speakers/page/0", componentBtn, ""),
		"toggle speaker":     componentPayload("%s", fmt.Sprintf("/speakers/toggle/%s/0", speakerA), componentBtn, ""),
		"add speaker":        componentPayload("%s", "/speakers/add", componentBtn, ""),
		"reset ally code":    componentPayload("%s", "/setup/reset-ally-code", componentBtn, ""),
		"priority default":   componentPayload("%s", "/setup/priority-default", componentBtn, ""),
		"bind caller role":   componentPayload("%s", "/setup/bind-role", componentRole, roleSelectData(selectedRole)),
		"refusal role pick":  componentPayload("%s", refusalRoleMenuID, componentRole, roleSelectData(selectedRole)),
		"wizard role":        componentPayload("%s", wizardRoleID, componentRole, roleSelectData(selectedRole)),
		"wizard owner chan":  componentPayload("%s", wizardOwnerChannelID, componentChan, channelSelectData(boundChannel)),
		"wizard speaker":     componentPayload("%s", wizardSpeakerChannelID(speakerA), componentChan, channelSelectData(boundChannel)),
		"wizard refresh":     componentPayload("%s", wizardRefreshID, componentBtn, ""),
		"wizard start":       componentPayload("%s", wizardStartID, componentBtn, ""),
		"bind manager role":  componentPayload("%s", "/setup/bind-manager-role", componentRole, roleSelectData(selectedRole)),
		"bind locale":        componentPayload("%s", "/setup/locale", componentText, `"values":["de"]`),
		"bind owner channel": componentPayload("%s", "/owner/bind-channel", componentChan, channelSelectData(boundChannel)),
		"bind speaker":       componentPayload("%s", fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA), componentChan, channelSelectData(boundChannel)),
	}
	for name, template := range routes {
		for _, perms := range []string{permNone, permManage} {
			t.Run(name+"/"+perms, func(t *testing.T) {
				t.Parallel()
				m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
				h := newInteractionHarness(t, m)
				resp := h.dispatch(fmt.Sprintf(template, memberJSON(perms)))
				wantEphemeral(t, resp, en.T("err.need_admin"))
				if len(m.bindings) != 0 {
					t.Errorf("bindings = %v, want none", m.bindings)
				}
			})
		}
	}
}

func TestRoleMenuRefusesUnassignableRoles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, data string
	}{
		{"everyone", roleSelectData(testGuildID)},
		{"managed", managedRoleSelectData(selectedRole)},
	}
	for _, customID := range []string{"/setup/bind-role", "/setup/bind-manager-role", refusalRoleMenuID, wizardRoleID} {
		for _, tt := range tests {
			t.Run(customID+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				m := &fakeManager{}
				h := newInteractionHarness(t, m)
				resp := h.dispatch(componentPayload(memberJSON(permAdmin), customID, componentRole, tt.data))
				wantEphemeral(t, resp, en.T("err.role_not_bindable"))
				if len(m.bindings) != 0 {
					t.Errorf("bindings = %v, want none", m.bindings)
				}
			})
		}
	}
}

func TestStartCommandLogsCarryNoRelayCode(t *testing.T) {
	const hostCode, guessedCode = "HOSTCODE", "GUESS234"
	buf := captureInfoLogs(t)

	host := newInteractionHarness(t, &fakeManager{startFn: func(guild.RaidMode) (ally.Code, error) { return hostCode, nil }})
	host.dispatch(slashPayload(memberJSON(permManage), "start"))
	host.followUp()

	guest := newInteractionHarness(t, &fakeManager{joinFn: failJoin(errors.New("boom"))})
	guest.dispatch(slashPayload(memberJSON(permManage), "start", stringOption("code", guessedCode)))
	guest.followUp()

	out := buf.String()
	if !strings.Contains(out, "voice raid started") || !strings.Contains(out, "failed to join relay session") {
		t.Fatalf("expected the start and join-failure log lines, got:\n%s", out)
	}
	for _, code := range []string{hostCode, guessedCode} {
		if strings.Contains(out, code) {
			t.Errorf("log carries a relay code (%s):\n%s", code, out)
		}
	}
}

// A /start or /setup that ends without a raid leaves a log line saying why, or
// a server that gives up there cannot be told from one that never tried.
func TestCommandsThatStartNoRaidLogWhy(t *testing.T) {
	denied := func() []manager.ChannelAccessWarning {
		return []manager.ChannelAccessWarning{
			{BotID: fakeOwnerBotID, ChannelID: boundChannel},
			{BotID: speakerA, ChannelID: boundChannel + 1},
			{BotID: speakerA + 1, ChannelID: boundChannel + 2},
		}
	}
	const refusal = `err="missing channel permissions" ownerDenied=true speakersDenied=2`
	tests := []struct {
		name     string
		m        *fakeManager
		perms    string
		command  string
		opts     []string
		followUp bool
		want     string
	}{
		{"start refused for permissions", &fakeManager{accessFn: denied}, permManage, "start", nil, true,
			`level=WARN msg="failed to start voice raid" guildID=` + testGuildID.String() + " " + refusal},
		{"join refused for permissions", &fakeManager{accessFn: denied}, permManage, "start", []string{stringOption("code", "CODE2345")}, true,
			`level=WARN msg="failed to join relay session" guildID=` + testGuildID.String() + " " + refusal},
		{"start opens the wizard at the role", newWizardServer().manager(), permAdminManage, "start", nil, false,
			`level=INFO msg="setup wizard opened" guildID=` + testGuildID.String() + " command=start missing=caller_role"},
		{"setup opens the wizard at the owner channel", newWizardServer().withRole().manager(), permAdminManage, "setup", nil, false,
			`level=INFO msg="setup wizard opened" guildID=` + testGuildID.String() + " command=setup missing=owner_channel"},
		{"start opens the wizard with no speaker", newWizardServer().withRole().withOwnerChannel().manager(), permAdminManage, "start", nil, false,
			`level=INFO msg="setup wizard opened" guildID=` + testGuildID.String() + " command=start missing=speaker"},
		{"start opens the wizard at a speaker with no channel", newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, 0).manager(), permAdminManage, "start", nil, false,
			`level=INFO msg="setup wizard opened" guildID=` + testGuildID.String() + " command=start missing=speaker_channel"},
		{"start refused without manager rights", &fakeManager{}, permNone, "start", nil, false,
			`level=INFO msg="command refused" guildID=` + testGuildID.String() + " command=start reason=need_manager"},
		{"setup refused without admin rights", &fakeManager{}, permManage, "setup", nil, false,
			`level=INFO msg="command refused" guildID=` + testGuildID.String() + " command=setup reason=need_admin"},
		{"start refused while a raid is active", &fakeManager{statusFn: activeStatus}, permManage, "start", nil, false,
			`level=INFO msg="command refused" guildID=` + testGuildID.String() + " command=start reason=raid_active"},
		{"start refused for an invalid relay code", &fakeManager{}, permManage, "start", []string{stringOption("code", "ABC")}, false,
			`level=INFO msg="command refused" guildID=` + testGuildID.String() + " command=start reason=invalid_code"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureInfoLogs(t)
			h := newInteractionHarness(t, tt.m)
			h.dispatch(slashPayload(memberJSON(tt.perms), tt.command, tt.opts...))
			if tt.followUp {
				h.followUp()
			}
			if out := logs.String(); strings.Count(out, tt.want) != 1 {
				t.Errorf("want one log line with\n%s\ngot:\n%s", tt.want, out)
			}
		})
	}
}

func captureInfoLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// syncBuffer lets a test read what a handler goroutine is still logging.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestToggleAndBindIgnoreUnregisteredSpeaker(t *testing.T) {
	t.Parallel()
	const stranger snowflake.ID = 777
	who := memberJSON(permAdmin)
	for name, payload := range map[string]string{
		"bind channel": componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", stranger), componentChan, channelSelectData(boundChannel)),
		"unbind":       componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", stranger), componentChan, channelSelectData()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
			h := newInteractionHarness(t, m)
			wantEphemeral(t, h.dispatch(payload), en.T("err.speaker_not_found"))
			if len(m.bindings) != 0 {
				t.Errorf("bindings = %v, want none for a speaker the guild never registered", m.bindings)
			}
		})
	}
}

func TestStartCommandRejectsMalformedRelayCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, code string
		wantJoined ally.Code
	}{
		{"too short", "ABC", ""},
		{"too long", strings.Repeat("A", 3000), ""},
		{"characters outside base32", "ABCD1890", ""},
		{"markdown", "[x](http://e)", ""},
		{"lowercase and padding are tolerated", " abcd2345 ", "ABCD2345"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{}
			h := newInteractionHarness(t, m)
			resp := h.dispatch(slashPayload(memberJSON(permManage), "start", stringOption("code", tt.code)))

			if tt.wantJoined != "" {
				h.followUp()
			} else {
				wantEphemeral(t, resp, en.T("raid.invalid_code"))
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			var want []ally.Code
			if tt.wantJoined != "" {
				want = []ally.Code{tt.wantJoined}
			}
			if !slices.Equal(m.joinCodes, want) {
				t.Errorf("JoinSession codes = %v, want %v", m.joinCodes, want)
			}
		})
	}
}

func TestCommandSpansCarryNoUserIdentifier(t *testing.T) {
	ended := spantest.Record()

	h := newInteractionHarness(t, &fakeManager{})
	h.dispatch(slashPayload(memberJSON(permManage), "status"))

	var found bool
	for _, span := range ended() {
		if span.Name() != "discord.command" {
			continue
		}
		found = true
		for _, attr := range span.Attributes() {
			if attr.Key == "user.id" || attr.Value.Emit() == "5" {
				t.Errorf("command span carries the invoking user's identifier in %q", attr.Key)
			}
		}
	}
	if !found {
		t.Fatal("no discord.command span recorded")
	}
}

// A raid is not active until every bot is in, so /setup checked only for an
// active raid and let every change through while one was still starting.
func TestSetupRefusedWhileARaidIsStarting(t *testing.T) {
	t.Parallel()
	who := memberJSON(permAdmin)
	routes := map[string]string{
		"open setup":      slashPayload(who, "setup"),
		"speaker channel": componentPayload(who, fmt.Sprintf("/speakers/bind-channel/%s/0", speakerA), componentChan, channelSelectData(boundChannel)),
		"owner channel":   componentPayload(who, "/owner/bind-channel", componentChan, channelSelectData(boundChannel)),
		"caller role":     componentPayload(who, "/setup/bind-role", componentRole, roleSelectData(selectedRole)),
		"reset ally code": componentPayload(who, "/setup/reset-ally-code", componentBtn, ""),
	}
	for name, payload := range routes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{
				statusFn:   statusWithSpeakers(1, true),
				startingFn: func(snowflake.ID) bool { return true },
			}
			h := newInteractionHarness(t, m)
			wantEphemeral(t, h.dispatch(payload), en.T("setup.blocked_active_raid"))
			if len(m.bindings) != 0 {
				t.Errorf("bindings = %v, want none", m.bindings)
			}
		})
	}
}
