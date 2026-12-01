package manager

import (
	"context"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	priorityTestCaller snowflake.ID = 771
	priorityTestOther  snowflake.ID = 772
)

const (
	pressed  = voice.SpeakingFlagMicrophone | voice.SpeakingFlagPriority
	released = voice.SpeakingFlagMicrophone
)

// priorityFilter builds a capture filter for a guild where priorityTestCaller
// holds the caller role and priorityTestOther is in voice without it.
func priorityFilter(t *testing.T) (*callerRoleFixture, *AllowFilter) {
	t.Helper()
	f := withCallerRole(newCallerRoleFixture(t))
	ch := roleTestChannels[testGuildID][0]
	putInVoice(f, priorityTestCaller, ch, false, roleTestCallerRoleID)
	putInVoice(f, priorityTestOther, ch, false, viewTestOtherRole)
	return f, f.m.buildAllowUserFilter(testGuildID, openView(t, f.m, testGuildID))
}

func TestPriorityMode_OffAdmitsEveryCaller(t *testing.T) {
	_, filter := priorityFilter(t)

	if filter.PriorityMode() {
		t.Fatal("priority mode is on by default")
	}
	if !filter.Check(priorityTestCaller) {
		t.Fatal("caller not relayed with priority mode off")
	}
	if filter.Check(priorityTestOther) {
		t.Fatal("member without the caller role relayed")
	}
}

func TestPriorityMode_RelaysCallerOnlyWhileKeyHeld(t *testing.T) {
	_, filter := priorityFilter(t)
	filter.SetPriorityMode(true)

	if filter.Check(priorityTestCaller) {
		t.Fatal("caller relayed before pressing the priority key")
	}
	filter.HandleSpeaking(priorityTestCaller, pressed)
	if !filter.Check(priorityTestCaller) {
		t.Fatal("caller not relayed while holding the priority key")
	}
	filter.HandleSpeaking(priorityTestCaller, released)
	if filter.Check(priorityTestCaller) {
		t.Fatal("caller still relayed after releasing the priority key")
	}
}

func TestPriorityMode_KeyNeverAdmitsANonCaller(t *testing.T) {
	_, filter := priorityFilter(t)
	filter.SetPriorityMode(true)
	filter.HandleSpeaking(priorityTestOther, pressed)

	if filter.Check(priorityTestOther) {
		t.Fatal("member without the caller role relayed because they held the priority key")
	}
}

// The view is rebuilt on every voice and member event; a caller holding the
// key must not be cut off by an unrelated refresh.
func TestPriorityMode_HeldKeySurvivesAViewRefresh(t *testing.T) {
	f, filter := priorityFilter(t)
	filter.SetPriorityMode(true)
	filter.HandleSpeaking(priorityTestCaller, pressed)

	putInVoice(f, 773, roleTestChannels[testGuildID][1], false, viewTestOtherRole)
	f.m.RefreshVoiceView(testGuildID)

	if !filter.Check(priorityTestCaller) {
		t.Fatal("held priority key forgotten after a voice view refresh")
	}
}

func TestPriorityMode_ClearForgetsTheKey(t *testing.T) {
	_, filter := priorityFilter(t)
	filter.SetPriorityMode(true)
	filter.HandleSpeaking(priorityTestCaller, pressed)

	filter.ClearPriority(priorityTestCaller)

	if filter.Check(priorityTestCaller) {
		t.Fatal("caller still relayed after their held key was cleared")
	}
}

// /start sets the mode before the raid's filter exists; the raid must start
// with it, and a later start without it must not inherit it.
func TestPriorityMode_SetBeforeStartAppliesToThatRaidOnly(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	putInVoice(f, priorityTestCaller, roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)

	f.m.PriorityModeForNextRaid(testGuildID, true)
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !f.m.PriorityMode(testGuildID) {
		t.Fatal("raid started without the priority mode set before /start")
	}
	if f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("caller relayed without the key in a raid started in priority mode")
	}
	cancel()
	if err := f.m.StopVoiceRaid(context.Background(), testGuildID); err != nil {
		t.Fatalf("stop: %v", err)
	}

	_, cancel, err = startHostRaid(t, f)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()
	if f.m.PriorityMode(testGuildID) {
		t.Fatal("a raid started without priority mode inherited it from the previous raid")
	}
}

func TestPriorityMode_SwitchedDuringARaid(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	putInVoice(f, priorityTestCaller, roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()

	f.m.SetPriorityMode(testGuildID, true)
	if !f.m.PriorityMode(testGuildID) || f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("priority mode switched on mid-raid did not gate the caller")
	}
	f.m.SetPriorityMode(testGuildID, false)
	if !f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("caller still gated after priority mode was switched off mid-raid")
	}
}

func TestPriorityMode_StatusShowsIt(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	f.m.PriorityModeForNextRaid(testGuildID, true)
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()

	if !f.m.GetStatus(testGuildID).PriorityMode {
		t.Fatal("status of a raid in priority mode does not say so")
	}
}

// Discord grants a member the union of their roles and @everyone, and
// Administrator implies every permission.
func TestCapturePriorityState(t *testing.T) {
	for _, tt := range []struct {
		name           string
		role, everyone discord.Permissions
		roleCached     bool
		want           string
	}{
		{"role has it", discord.PermissionPrioritySpeaker, 0, true, "yes"},
		{"role lacks it", discord.PermissionSpeak, 0, true, "no"},
		{"@everyone has it", discord.PermissionSpeak, discord.PermissionPrioritySpeaker, true, "yes"},
		{"role is Administrator", discord.PermissionAdministrator, 0, true, "yes"},
		{"role not cached", 0, 0, false, "unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCallerRoleFixture(t)
			f.caches.AddRole(discord.Role{ID: snowflake.ID(testGuildID), GuildID: testGuildID, Permissions: tt.everyone})
			if tt.roleCached {
				f.caches.AddRole(discord.Role{ID: 774, GuildID: testGuildID, Permissions: tt.role})
			}
			if got := capturePriorityState(f.caches, testGuildID, 774); got != tt.want {
				t.Errorf("capturePriorityState = %q, want %q", got, tt.want)
			}
		})
	}
}

// The /status switch acts on a running raid only: a click that lands after the
// raid ended must not leave a request behind for the next one.
func TestPriorityMode_SwitchWithoutARaidLeavesTheNextRaidAlone(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	if f.m.SetPriorityMode(testGuildID, true) {
		t.Fatal("SetPriorityMode reported a switch with no raid running")
	}

	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()
	if f.m.PriorityMode(testGuildID) {
		t.Fatal("a switch made with no raid running turned priority mode on for the next raid")
	}
}

func TestPriorityMode_SpeakingMessagesReachTheRaid(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	putInVoice(f, priorityTestCaller, roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)

	f.m.handleSpeaking(testGuildID, priorityTestCaller, pressed) // no raid yet: dropped, no panic

	f.m.PriorityModeForNextRaid(testGuildID, true)
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()

	if f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("a press before the raid existed was kept")
	}
	f.m.handleSpeaking(testGuildID, priorityTestCaller, pressed)
	if !f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("a press during the raid did not reach its filter")
	}
	f.m.ClearPriority(testGuildID, priorityTestCaller)
	if f.m.sessionFilter(testGuildID).Check(priorityTestCaller) {
		t.Fatal("ClearPriority on the service did not reach the raid's filter")
	}
}

// A second /start is refused while a raid runs; its priority option and the
// undo on failure must not reach the raid that is running.
func TestPriorityMode_RefusedStartLeavesTheRunningRaidAlone(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	f.m.PriorityModeForNextRaid(testGuildID, true)
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()

	// What the /start handler does around a start that fails.
	f.m.PriorityModeForNextRaid(testGuildID, false)
	f.m.ForgetPriorityModeRequest(testGuildID)
	if !f.m.PriorityMode(testGuildID) {
		t.Fatal("a refused /start switched priority mode off in the running raid")
	}

	f.m.SetPriorityMode(testGuildID, false)
	f.m.PriorityModeForNextRaid(testGuildID, true)
	f.m.ForgetPriorityModeRequest(testGuildID)
	if f.m.PriorityMode(testGuildID) {
		t.Fatal("a refused /start with priority on switched it on in the running raid")
	}
}

// /setup's default applies when /start does not say; the /start option wins
// when it does; a request is gone once a raid has used it.
func TestPriorityMode_StartFallsBackToTheSetupDefault(t *testing.T) {
	tests := []struct {
		name    string
		def     bool
		request *bool
		wantOn  bool
	}{
		{"no default, no option", false, nil, false},
		{"default on, no option", true, nil, true},
		{"default on, option off", true, boolPtr(false), false},
		{"default off, option on", false, boolPtr(true), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := withCallerRole(newCallerRoleFixture(t))
			f.m.store.SetPriorityModeDefault(testGuildID, tt.def)
			if tt.request != nil {
				f.m.PriorityModeForNextRaid(testGuildID, *tt.request)
			}
			_, cancel, err := startHostRaid(t, f)
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			defer cancel()
			defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()
			if got := f.m.PriorityMode(testGuildID); got != tt.wantOn {
				t.Fatalf("raid priority mode = %v, want %v", got, tt.wantOn)
			}
		})
	}
}

func TestPriorityMode_ForgottenRequestFallsBackToTheDefault(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	f.m.store.SetPriorityModeDefault(testGuildID, true)
	f.m.PriorityModeForNextRaid(testGuildID, false)
	f.m.ForgetPriorityModeRequest(testGuildID)

	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()
	if !f.m.PriorityMode(testGuildID) {
		t.Fatal("a forgotten /start request still overrode the /setup default")
	}
}

func boolPtr(b bool) *bool { return &b }

// The status names a capture role without Priority Speaker while a raid runs
// in priority mode: callers without it may never send the key.
func TestPriorityMode_StatusFlagsACaptureRoleWithoutPrioritySpeaker(t *testing.T) {
	for _, tt := range []struct {
		name     string
		perms    discord.Permissions
		priority bool
		want     bool
	}{
		{"role lacks it", discord.PermissionSpeak, true, true},
		{"role has it", discord.PermissionSpeak | discord.PermissionPrioritySpeaker, true, false},
		{"priority mode off", discord.PermissionSpeak, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := withCallerRole(newCallerRoleFixture(t))
			f.caches.AddRole(discord.Role{ID: roleTestCallerRoleID, GuildID: testGuildID, Permissions: tt.perms})
			f.m.PriorityModeForNextRaid(testGuildID, tt.priority)
			_, cancel, err := startHostRaid(t, f)
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			defer cancel()
			defer func() { _ = f.m.StopVoiceRaid(context.Background(), testGuildID) }()
			if got := f.m.GetStatus(testGuildID).CaptureRoleLacksPriority; got != tt.want {
				t.Fatalf("CaptureRoleLacksPriority = %v, want %v", got, tt.want)
			}
		})
	}
}

// priorityModeGauge collects gdc.session.priority_mode by guild ID.
func priorityModeGauge(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	got := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != "gdc.session.priority_mode" {
				continue
			}
			for _, dp := range md.Data.(metricdata.Gauge[int64]).DataPoints {
				g, _ := dp.Attributes.Value("guild_id")
				got[g.AsString()] = dp.Value
			}
		}
	}
	return got
}

// The gauge follows the running raid, including a switch made from /status,
// and disappears when the raid ends.
func TestPriorityMode_GaugeFollowsTheRunningRaid(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	reader := withRecordedMetrics(t, f)
	if err := f.m.metrics.Session.RegisterPriorityMode(f.m.observePriorityMode); err != nil {
		t.Fatalf("register: %v", err)
	}
	guildKey := testGuildID.String()

	if got := priorityModeGauge(t, reader); len(got) != 0 {
		t.Fatalf("gauge before any raid = %v, want no series", got)
	}
	_, cancel, err := startHostRaid(t, f)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer cancel()
	if got, ok := priorityModeGauge(t, reader)[guildKey]; !ok || got != 0 {
		t.Fatalf("raid without priority mode: gauge = %v (present %v), want 0", got, ok)
	}
	f.m.SetPriorityMode(testGuildID, true)
	if got := priorityModeGauge(t, reader)[guildKey]; got != 1 {
		t.Fatalf("after switching priority mode on: gauge = %v, want 1", got)
	}
	if err := f.m.StopVoiceRaid(context.Background(), testGuildID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if got := priorityModeGauge(t, reader); len(got) != 0 {
		t.Fatalf("gauge after the raid ended = %v, want no series", got)
	}
}
