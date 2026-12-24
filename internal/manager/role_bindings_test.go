package manager

import (
	"testing"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/store"
)

const (
	callerRole  = snowflake.ID(810)
	managerRole = snowflake.ID(811)
)

func boundRoles(st store.Store) map[store.RoleType]snowflake.ID {
	got := map[store.RoleType]snowflake.ID{}
	for _, rt := range []store.RoleType{store.RoleTypeCaller, store.RoleTypeManager} {
		if id, ok := st.GetBoundRole(testGuildID, rt); ok {
			got[rt] = id
		}
	}
	return got
}

func assertRoles(t *testing.T, st store.Store, want map[store.RoleType]snowflake.ID) {
	t.Helper()
	got := boundRoles(st)
	if len(got) != len(want) {
		t.Fatalf("bound roles = %v, want %v", got, want)
	}
	for rt, id := range want {
		if got[rt] != id {
			t.Errorf("bound roles = %v, want %v", got, want)
		}
	}
}

func bindBothRoles() store.Store {
	st := store.NewInMemoryStore()
	st.BindRole(testGuildID, store.RoleTypeCaller, callerRole)
	st.BindRole(testGuildID, store.RoleTypeManager, managerRole)
	return st
}

// A deleted caller role left bound makes the raid relay nobody, and /setup
// never asks for a new one because a role is still set.
func TestRoleDeleted_UnbindsOnlyTheDeletedRole(t *testing.T) {
	cases := []struct {
		name    string
		deleted snowflake.ID
		want    map[store.RoleType]snowflake.ID
	}{
		{"caller role", callerRole, map[store.RoleType]snowflake.ID{store.RoleTypeManager: managerRole}},
		{"manager role", managerRole, map[store.RoleType]snowflake.ID{store.RoleTypeCaller: callerRole}},
		{"another role", snowflake.ID(812), map[store.RoleType]snowflake.ID{store.RoleTypeCaller: callerRole, store.RoleTypeManager: managerRole}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := bindBothRoles()
			bindingsService(st, &bot.Client{Caches: cache.New()}).RoleDeleted(testGuildID, c.deleted)
			assertRoles(t, st, c.want)
		})
	}
}

// A role deleted while the process was down produces no delete event. The
// guild's roles, cached from the GUILD_CREATE every connect delivers, are the
// only signal left.
func TestPruneDeletedRoles_UnbindsRolesDeletedWhileOffline(t *testing.T) {
	st := bindBothRoles()
	caches := cache.New(cache.WithCaches(cache.FlagsAll))
	caches.AddRole(discord.Role{ID: testGuildID, GuildID: testGuildID})
	caches.AddRole(discord.Role{ID: managerRole, GuildID: testGuildID})

	bindingsService(st, &bot.Client{Caches: caches}).PruneDeletedRoles(testGuildID)

	assertRoles(t, st, map[store.RoleType]snowflake.ID{store.RoleTypeManager: managerRole})
}

// Every guild has the @everyone role, so an empty role cache means the roles
// were never loaded, not that they were all deleted.
func TestPruneDeletedRoles_KeepsBindingsWhenNoRolesAreCached(t *testing.T) {
	st := bindBothRoles()

	bindingsService(st, &bot.Client{Caches: cache.New(cache.WithCaches(cache.FlagsAll))}).PruneDeletedRoles(testGuildID)

	assertRoles(t, st, map[store.RoleType]snowflake.ID{store.RoleTypeCaller: callerRole, store.RoleTypeManager: managerRole})
}
