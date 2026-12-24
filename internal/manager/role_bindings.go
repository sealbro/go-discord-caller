package manager

import (
	"log/slog"

	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/store"
)

// RoleDeleted unbinds the caller or manager role of guildID when it is the
// deleted role. A deleted caller role left bound would relay nobody while
// /setup still counted the guild as set up.
func (m *Service) RoleDeleted(guildID, roleID snowflake.ID) {
	m.unbindRoles(guildID, func(boundID snowflake.ID) bool { return boundID == roleID })
}

// PruneDeletedRoles unbinds the roles of guildID that are missing from the
// owner's role cache, which every GUILD_CREATE refills in full. It catches the
// roles deleted while the process was down.
func (m *Service) PruneDeletedRoles(guildID snowflake.ID) {
	caches := m.ownerClient.Caches
	// Every guild has the @everyone role, so no cached role means none loaded.
	if caches.RolesLen(guildID) == 0 {
		return
	}
	m.unbindRoles(guildID, func(boundID snowflake.ID) bool {
		_, exists := caches.Role(guildID, boundID)
		return !exists
	})
}

func (m *Service) unbindRoles(guildID snowflake.ID, gone func(roleID snowflake.ID) bool) {
	for _, roleType := range []store.RoleType{store.RoleTypeCaller, store.RoleTypeManager} {
		roleID, ok := m.store.GetBoundRole(guildID, roleType)
		if !ok || !gone(roleID) {
			continue
		}
		m.store.UnbindRole(guildID, roleType)
		slog.Info("unbound deleted role",
			slog.String("type", string(roleType)),
			slog.String("guildID", guildID.String()),
			slog.String("roleID", roleID.String()),
		)
	}
}
