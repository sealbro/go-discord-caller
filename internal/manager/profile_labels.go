package manager

import (
	"context"
	"runtime/pprof"

	"github.com/disgoorg/snowflake/v2"
)

// withGuildProfileLabel runs fn with the guild's ID as a profiling label.
// Goroutines inherit the labels of the goroutine that starts them, so every
// goroutine started while a raid is built or a bot rejoins, the voice
// library's included, carries the guild into the CPU profile.
func withGuildProfileLabel(ctx context.Context, guildID snowflake.ID, fn func(context.Context)) {
	pprof.Do(ctx, pprof.Labels("guild_id", guildID.String()), fn)
}
