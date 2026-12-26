package bot

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/store"
)

const (
	wizardRole     snowflake.ID = 1301
	wizardInvitee  snowflake.ID = 1311
	wizardSpeaker1 snowflake.ID = 1321
	wizardSpeaker2 snowflake.ID = 1322
)

// wizardServer is a guild's setup that the fake manager reads and the wizard's
// bindings change, so a test can walk the wizard from step to step.
type wizardServer struct {
	mu       sync.Mutex
	role     *snowflake.ID
	speakers map[snowflake.ID]*guild.Speaker
	bound    map[snowflake.ID]snowflake.ID
	invite   bool // a pool bot is free to invite
}

func newWizardServer() *wizardServer {
	return &wizardServer{speakers: map[snowflake.ID]*guild.Speaker{}, bound: map[snowflake.ID]snowflake.ID{}, invite: true}
}

func (s *wizardServer) withRole() *wizardServer {
	r := wizardRole
	s.role = &r
	return s
}

func (s *wizardServer) withOwnerChannel() *wizardServer {
	s.bound[fakeOwnerBotID] = boundChannel
	return s
}

func (s *wizardServer) withSpeaker(id snowflake.ID, channel snowflake.ID) *wizardServer {
	s.speakers[id] = &guild.Speaker{ID: id, Username: "speaker-" + id.String(), Enabled: true}
	if channel != 0 {
		s.bound[id] = channel
	}
	return s
}

func (s *wizardServer) manager() *fakeManager {
	return &fakeManager{
		statusFn: func(g snowflake.ID) guild.Status {
			s.mu.Lock()
			defer s.mu.Unlock()
			st := guild.NewStatus(g, 0)
			st.CallerRoleID = s.role
			for id, sp := range s.speakers {
				cp := *sp
				st.Speakers[id] = &cp
			}
			return *st
		},
		boundFn: func(_, botID snowflake.ID) (snowflake.ID, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			ch, ok := s.bound[botID]
			return ch, ok
		},
		nextSpeakerFn: func() (snowflake.ID, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return wizardInvitee, s.invite
		},
		toggleFn: func(sp snowflake.ID, enabled bool) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.speakers[sp].Enabled = enabled
			return nil
		},
		onBind: func(c bindCall) {
			s.mu.Lock()
			defer s.mu.Unlock()
			switch c.op {
			case "bind-role":
				r, _ := snowflake.Parse(c.value)
				s.role = &r
			case "bind-channel":
				bot, _ := snowflake.Parse(c.target)
				ch, _ := snowflake.Parse(c.value)
				s.bound[bot] = ch
			}
		},
	}
}

// componentIDs lists a message's interactive components: custom IDs, and link
// buttons as linkID(url).
func componentIDs(components []discord.LayoutComponent) []string {
	var ids []string
	for _, c := range components {
		row, ok := c.(discord.ActionRowComponent)
		if !ok {
			continue
		}
		for _, ic := range row.Components {
			switch v := ic.(type) {
			case discord.ButtonComponent:
				if v.URL != "" {
					ids = append(ids, linkID(v.URL))
					continue
				}
				ids = append(ids, v.CustomID)
			case discord.RoleSelectMenuComponent:
				ids = append(ids, v.CustomID)
			case discord.ChannelSelectMenuComponent:
				ids = append(ids, v.CustomID)
			}
		}
	}
	return ids
}

// wantTranslated fails when a message shows a translation key or an empty
// placeholder, which is what a text that fails to render turns into.
func wantTranslated(t *testing.T, content string, components []discord.LayoutComponent) {
	t.Helper()
	texts := []string{content}
	for _, c := range components {
		if row, ok := c.(discord.ActionRowComponent); ok {
			for _, ic := range row.Components {
				if b, ok := ic.(discord.ButtonComponent); ok {
					texts = append(texts, b.Label)
				}
			}
		}
	}
	for _, text := range texts {
		if keyLike.MatchString(text) || strings.Contains(text, "<no value>") {
			t.Errorf("untranslated text on screen: %q", text)
		}
	}
}

var keyLike = regexp.MustCompile(`^\w+(\.\w+)+$`)

func wizardHeader(step int) string {
	return en.T("wizard.title", "Step", step, "Steps", wizardSteps)
}

func TestWizardAsksForWhatIsMissing(t *testing.T) {
	t.Parallel()
	footer := []string{wizardFullSetupID, guideID}
	invite := linkID(installURL(wizardInvitee, testGuildID))
	tests := []struct {
		name   string
		server *wizardServer
		step   int
		text   string
		ids    []string
	}{
		{"no caller role", newWizardServer(), 1, en.T("wizard.role"),
			append([]string{wizardRoleID}, footer...)},
		{"no owner channel", newWizardServer().withRole(), 2, en.T("wizard.owner_channel", "Bot", "<@"+fakeOwnerBotID.String()+">"),
			append([]string{wizardOwnerChannelID}, footer...)},
		{"no speaker yet", newWizardServer().withRole().withOwnerChannel(), 3, en.T("wizard.invite"),
			append([]string{invite, wizardRefreshID}, footer...)},
		{"a speaker without a channel", newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, 0), 3,
			en.T("wizard.speaker_channel", "Bot", "<@"+wizardSpeaker1.String()+">"),
			append([]string{wizardSpeakerChannelID(wizardSpeaker1)}, footer...)},
		{"no speaker free to invite", func() *wizardServer {
			s := newWizardServer().withRole().withOwnerChannel()
			s.invite = false
			return s
		}(), 3, en.T("wizard.no_more_speakers"), footer},
		{"one speaker ready", newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1), 4,
			en.T("wizard.ready", "Ready", 1), []string{wizardStartID, wizardFullSetupID, guideID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := &CommandHandlers{manager: tt.server.manager(), aboutURL: testAboutURL}
			content, components := h.buildWizardMessage(testGuildID, en)
			wantTranslated(t, content, components)
			if want := wizardHeader(tt.step) + "\n" + tt.text; !strings.HasPrefix(content, want) {
				t.Errorf("wizard =\n%s\nwant it to start with\n%s", content, want)
			}
			if got := componentIDs(components); !slices.Equal(got, tt.ids) {
				t.Errorf("components = %v, want %v", got, tt.ids)
			}
		})
	}
}

// /setup opens the wizard only while a raid cannot start; a server that can
// start gets the full menu even with fewer speakers than the wizard asks for.
func TestSetupOpensTheWizardUntilARaidCanStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		server *wizardServer
		wizard bool
	}{
		{"nothing set up", newWizardServer(), true},
		{"no owner channel", newWizardServer().withRole(), true},
		{"no speaker with a channel", newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, 0), true},
		{"one speaker ready", newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, tt.server.manager())
			resp := h.dispatch(slashPayload(memberJSON(permAdmin), "setup"))
			msg := resp.data.(discord.MessageCreate)
			if got := strings.HasPrefix(msg.Content, "🧭"); got != tt.wizard {
				t.Errorf("wizard opened = %v, want %v:\n%s", got, tt.wizard, msg.Content)
			}
			if msg.Flags&discord.MessageFlagEphemeral == 0 {
				t.Error("setup reply must be ephemeral")
			}
		})
	}
}

// Walks the wizard the way an admin does: each answer is bound and the message
// moves to the next step.
func TestWizardBindsEachAnswer(t *testing.T) {
	t.Parallel()
	server := newWizardServer().withSpeaker(wizardSpeaker1, 0)
	server.speakers[wizardSpeaker1].Enabled = false
	m := server.manager()
	h := newInteractionHarness(t, m)
	admin := memberJSON(permAdmin)

	wantUpdate(t, h.dispatch(componentPayload(admin, wizardRoleID, componentRole, roleSelectData(selectedRole))), wizardHeader(2))
	wantUpdate(t, h.dispatch(componentPayload(admin, wizardOwnerChannelID, componentChan, channelSelectData(boundChannel))), wizardHeader(3))
	// One speaker is enough to start; more are added later in /setup.
	wantUpdate(t, h.dispatch(componentPayload(admin, wizardSpeakerChannelID(wizardSpeaker1), componentChan, channelSelectData(boundChannel+1))), wizardHeader(4))

	m.mu.Lock()
	defer m.mu.Unlock()
	want := []bindCall{
		{"bind-role", string(store.RoleTypeCaller), selectedRole.String()},
		{"bind-channel", fakeOwnerBotID.String(), boundChannel.String()},
		{"bind-channel", wizardSpeaker1.String(), (boundChannel + 1).String()},
	}
	if !slices.Equal(m.bindings, want) {
		t.Errorf("bindings = %v, want %v", m.bindings, want)
	}
	if want := []toggleCall{{wizardSpeaker1, true}}; !slices.Equal(m.toggleCalls, want) {
		t.Errorf("toggles = %v, want the disabled speaker turned on %v", m.toggleCalls, want)
	}
}

// The wizard waits for a speaker the admin invites in their browser: when the
// bot joins, the message moves on by itself while Discord still accepts edits.
func TestSpeakerJoinMovesTheWizardOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newWizardServer().withRole().withOwnerChannel()
		h := newInteractionHarness(t, server.manager())
		cmd := h.commandHandlers()
		h.dispatch(slashPayload(memberJSON(permAdmin), "setup"))

		cmd.SpeakerJoined(testGuildID, wizardInvitee)
		h.noFollowUpNow("a bot that is not a registered speaker")

		server.withSpeaker(wizardInvitee, 0)
		time.Sleep(wizardTokenTTL - time.Second)
		cmd.SpeakerJoined(testGuildID, wizardInvitee)
		want := wizardHeader(3) + "\n" + en.T("wizard.speaker_channel", "Bot", "<@"+wizardInvitee.String()+">")
		if got := h.followUp(); !strings.HasPrefix(got, want) {
			t.Errorf("wizard edited to %q, want %q", got, want)
		}
		if got, want := <-h.buttons, []string{wizardSpeakerChannelID(wizardInvitee), wizardFullSetupID, guideID}; !slices.Equal(got, want) {
			t.Errorf("edited components = %v, want %v", got, want)
		}

		time.Sleep(2 * time.Second)
		cmd.SpeakerJoined(testGuildID, wizardInvitee)
		h.noFollowUpNow("an expired interaction token")
	})
}

// The Add Speaker page showed the invite steps for good: once the invited bot
// joined, the admin had to go back through Bind Speakers to give it a channel.
func TestSpeakerJoinMovesTheAddSpeakerPageOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1)
		h := newInteractionHarness(t, server.manager())
		cmd := h.commandHandlers()
		h.dispatch(componentPayload(memberJSON(permAdmin), "/speakers/add", componentBtn, ""))

		server.withSpeaker(wizardInvitee, 0)
		cmd.SpeakerJoined(testGuildID, wizardInvitee)

		want := en.T("wizard.speaker_channel", "Bot", "<@"+wizardInvitee.String()+">")
		if got := h.followUp(); !strings.HasPrefix(got, want) {
			t.Errorf("add speaker page edited to %q, want %q", got, want)
		}
		wantIDs := []string{"/speakers/bind-channel/" + wizardInvitee.String() + "/0", "/speakers/menu", "/speakers/add"}
		if got := <-h.buttons; !slices.Equal(got, wantIDs) {
			t.Errorf("edited components = %v, want %v", got, wantIDs)
		}

		server.withSpeaker(wizardSpeaker2, 0)
		cmd.SpeakerJoined(testGuildID, wizardSpeaker2)
		h.noFollowUpNow("a second join after the page moved on")
	})
}

// An admin who left the Add Speaker page must not have the page they moved to
// replaced when the bot joins later.
func TestSpeakerJoinLeavesThePageTheAdminMovedTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newWizardServer().withRole().withOwnerChannel()
		h := newInteractionHarness(t, server.manager())
		cmd := h.commandHandlers()
		admin := memberJSON(permAdmin)
		h.dispatch(componentPayload(admin, "/speakers/add", componentBtn, ""))
		h.dispatch(componentPayload(admin, "/speakers/menu", componentBtn, ""))

		server.withSpeaker(wizardInvitee, 0)
		cmd.SpeakerJoined(testGuildID, wizardInvitee)
		h.noFollowUpNow("a join after the admin went back to the main menu")
	})
}

func TestMemberJoinNotifiesAfterTheSpeakerIsRegistered(t *testing.T) {
	t.Parallel()
	f := &fakeManager{}
	seededFirst := make(chan bool, 1)
	notify := func(g, u snowflake.ID) {
		seeded := f.snapshotCalls().trySeedCalls
		seededFirst <- slices.Contains(seeded, snowflakePair{g, u})
	}
	onGuildMemberAdd(f, []func(snowflake.ID, snowflake.ID){notify})(&events.GuildMemberJoin{
		GenericGuildMember: &events.GenericGuildMember{
			GenericEvent: events.NewGenericEvent(newTestClient(), 0, 0),
			GuildID:      testGuildID,
			Member:       discord.Member{User: discord.User{ID: wizardInvitee, Bot: true}},
		},
	})
	select {
	case ok := <-seededFirst:
		if !ok {
			t.Error("the wizard was told before the speaker was registered")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the joined speaker was never passed on")
	}
}

func TestWizardStartsAManyCallersRaid(t *testing.T) {
	t.Parallel()
	server := newWizardServer().withRole().withOwnerChannel().
		withSpeaker(wizardSpeaker1, boundChannel+1).withSpeaker(wizardSpeaker2, boundChannel+2)
	m := server.manager()
	h := newInteractionHarness(t, m)

	upd := wantUpdate(t, h.dispatch(componentPayload(memberJSON(permAdmin), wizardStartID, componentBtn, "")),
		en.T("wizard.starting"))
	if upd.Components == nil || len(*upd.Components) != 0 {
		t.Errorf("starting message still carries components: %v", upd.Components)
	}
	if got := h.followUp(); !strings.HasPrefix(got, en.T("raid.started")) {
		t.Errorf("follow-up = %q, want the start reply", got)
	}
	if got, want := <-h.buttons, []string{"/status/show", "/status/stop"}; !slices.Equal(got, want) {
		t.Errorf("start reply buttons = %v, want %v", got, want)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if want := []guild.RaidMode{guild.RaidModeGuildCaller}; !slices.Equal(m.startModes, want) {
		t.Errorf("started modes = %v, want %v", m.startModes, want)
	}
}

func TestWizardChangesNothingDuringARaid(t *testing.T) {
	t.Parallel()
	server := newWizardServer().withRole().withSpeaker(wizardSpeaker1, 0)
	server.speakers[wizardSpeaker1].Enabled = false
	m := server.manager()
	m.hasActiveFn = func(snowflake.ID) bool { return true }
	h := newInteractionHarness(t, m)
	admin := memberJSON(permAdmin)

	for _, payload := range []string{
		componentPayload(admin, wizardOwnerChannelID, componentChan, channelSelectData(boundChannel)),
		componentPayload(admin, wizardSpeakerChannelID(wizardSpeaker1), componentChan, channelSelectData(boundChannel)),
	} {
		wantEphemeral(t, h.dispatch(payload), en.T("setup.blocked_active_raid"))
	}
	wantEphemeral(t, h.dispatch(componentPayload(admin, wizardStartID, componentBtn, "")), en.T("raid.already_active"))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.bindings)+len(m.toggleCalls)+len(m.startModes) != 0 {
		t.Errorf("during a raid the wizard bound %v, toggled %v, started %v", m.bindings, m.toggleCalls, m.startModes)
	}
}

// An administrator's /start on a server that cannot host a raid yet opens the
// wizard, like /setup; everyone else, and a join by relay code, starts as before.
func TestStartOpensTheWizardUntilARaidCanStart(t *testing.T) {
	t.Parallel()
	ready := func() *wizardServer {
		return newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1)
	}
	withCode := []string{stringOption("code", "CODE2345")}
	tests := []struct {
		name    string
		server  *wizardServer
		perms   string
		opts    []string
		wizard  bool
		attempt bool
	}{
		{"admin, nothing set up", newWizardServer(), permAdminManage, nil, true, false},
		{"admin, no speaker with a channel", newWizardServer().withRole().withOwnerChannel(), permAdminManage, nil, true, false},
		{"admin, ready", ready(), permAdminManage, nil, false, true},
		{"manager, nothing set up", newWizardServer(), permManage, nil, false, true},
		{"admin joining by code", newWizardServer(), permAdminManage, withCode, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := tt.server.manager()
			h := newInteractionHarness(t, m)
			resp := h.dispatch(slashPayload(memberJSON(tt.perms), "start", tt.opts...))
			if tt.wizard {
				msg, ok := resp.data.(discord.MessageCreate)
				if !ok || !strings.HasPrefix(msg.Content, "🧭") || msg.Flags&discord.MessageFlagEphemeral == 0 {
					t.Fatalf("response = %v %#v, want the wizard as an ephemeral message", resp.typ, resp.data)
				}
			} else {
				if resp.typ != discord.InteractionResponseTypeDeferredCreateMessage {
					t.Fatalf("response type = %v, want the deferred start", resp.typ)
				}
				h.followUp()
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if attempted := len(m.startModes)+len(m.joinCodes) > 0; attempted != tt.attempt {
				t.Errorf("raid attempted = %v, want %v", attempted, tt.attempt)
			}
		})
	}
}
