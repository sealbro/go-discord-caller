# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.24.1] - 2027-01-01

### Added
- **Refused commands are logged**: a command that ends at a refusal only the member sees, such as missing rights, a raid already running or an invalid relay code on `/start`, now logs `command refused` with the command and the reason. ([#257](https://github.com/sealbro/go-discord-caller/pull/257))

### Changed
- **Joining an allied raid asks for setup first**: on a server with no speaker bot or owner channel bound, `/start` with a code now says what to set up, even when the code has no raid running behind it. Before, it reported the code first and asked for setup only on the next try. ([#255](https://github.com/sealbro/go-discord-caller/pull/255))
- **Rebuilt caller audio is split by how it was filled**: `gdc_opus_receive_frames_recovered_total` now carries `method`, `fec` for a frame rebuilt from the caller's next packet and `plc` for one concealed, so the dashboard shows how much loss FEC actually repairs. A frame counts as `fec` only when that packet really carries FEC data. ([#256](https://github.com/sealbro/go-discord-caller/pull/256))

## [0.24.0] - 2026-12-31

### Added
- **`/status` shows when the raid started**: the **Voice Raid** line of a manager's `/status` ends with how long ago it started, such as "3 minutes ago", in each viewer's own language and time zone. ([#254](https://github.com/sealbro/go-discord-caller/pull/254))
- **The start reply says when an idle raid stops**: `/start` and joining an allied raid end with "Stops by itself after 5 minutes with nobody calling or listening", using the configured `SESSION_IDLE_TIMEOUT`. Left out when the idle stop is off. ([#254](https://github.com/sealbro/go-discord-caller/pull/254))
- **Mixer encoding can be made cheaper**: `MIXER_COMPLEXITY` (0 to 10, default 8) sets the Opus encoder complexity of mixed audio and `MIXER_FEC` (default `on`) its loss protection. `MIXER_COMPLEXITY=5` sounds about the same and takes about 45% less encoding CPU. Loss protection stays on at every complexity unless `MIXER_FEC=off`. ([#253](https://github.com/sealbro/go-discord-caller/pull/253))
- **Lost caller audio is counted**: `gdc_opus_receive_frames_missing_total` counts frames missing from a caller's stream before it reaches the bot, by `guild_id` and `region`, sent only while they occur. ([#252](https://github.com/sealbro/go-discord-caller/pull/252))

### Fixed
- **A caller's audio no longer skips when a packet is lost on the way to the bot**: with several callers mixed, up to two lost frames in a row are rebuilt from the caller's next packet, so no words are cut. `gdc_opus_receive_frames_recovered_total` counts them. ([#252](https://github.com/sealbro/go-discord-caller/pull/252))

## [0.23.0] - 2026-12-29

### Added
- **A warning when most of a channel holds the capture role**: if over 60% of the members in a relayed channel hold it, with at least three there, the `/start` reply and a manager's `/status` name the channel and say to give the role only to shot callers. ([#251](https://github.com/sealbro/go-discord-caller/pull/251))
- **Mixed audio can be mono**: set `MIXER_CHANNELS=mono` to mix in one channel, which sounds the same for voice and takes about a third less CPU. The default stays `stereo`. ([#250](https://github.com/sealbro/go-discord-caller/pull/250))
- **Frames a bot drops while alone in its channel, per server**: `gdc_dave_unsent_alone_total` counts them by `guild_id` and `bot_user_id`, sent only while they occur. ([#249](https://github.com/sealbro/go-discord-caller/pull/249))

### Fixed
- **A guest server no longer sends the host's audio to bots in empty channels**: they get audio again as soon as someone joins. ([#249](https://github.com/sealbro/go-discord-caller/pull/249))

## [0.22.0] - 2026-12-27

### Added
- **`/status` for everyone**: members see whether a raid is running and that administrators can give them the capture role. Callers see whether they are heard and get **Mute me**. Managers get a **Callers** list. The new command description may take up to an hour to appear. ([#245](https://github.com/sealbro/go-discord-caller/pull/245))
- **Priority mode is suggested for crowded raids**: with two or more callers per bot, the `/start` reply and a manager's `/status` suggest priority mode, with the keybind callers need and a button to turn it on. ([#246](https://github.com/sealbro/go-discord-caller/pull/246))

### Changed
- **`SETUP_GUIDE_URL` is replaced by `ABOUT_URL`**: rename the variable when upgrading. Without `ABOUT_URL` the Guide and About buttons are hidden. ([#245](https://github.com/sealbro/go-discord-caller/pull/245))
- **Fewer idle metric series**: per-server and per-bot counters and the raid gauges are sent only for `METRICS_COUNTER_TAIL` (default `5m`) after they change, about 600 fewer series. `rate()` and `increase()` work as before. Read live raids from `gdc_session_mode`, not from raw counter values. ([#247](https://github.com/sealbro/go-discord-caller/pull/247))

## [0.21.1] - 2026-12-25

### Added
- **`/status` and the raid start reply show the running raid's mode**: a Mode line names it, such as Squad callers (host) or Squad callers (guest), in the server's language. The start reply shows the mode actually used, which is the server default from `/setup` when `/start` names none.

### Fixed
- **Speaker bots leave the moment a raid stops**: they used to stay 2 to 7 seconds while the bot undeafened them one by one. They now leave at once, and a speaker is undeafened at its next join only when its channel has a caller to hear.

## [0.21.0] - 2026-12-25

### Added
- **Default raid mode in `/setup`**: pick the mode `/start` uses when it names none, so a server that always runs Squad callers or Lead and squads just runs `/start`. `/start mode:` still picks another mode for one raid. Joining another server's raid with a code is unchanged. The `/start` hint pointing to `/setup` may take up to an hour to appear.
- **Store file encrypted at rest**: set `STORE_ENCRYPTION_KEY` (base64 of 32 bytes) and the bot encrypts its setup file with AES-256-GCM. An existing plain file is read and rewritten encrypted within a second. Keep the key: without it the bot refuses to start rather than overwrite the setup. Unset, the file stays plain YAML as before.
- **Log says why `/start` did not start a raid**: a start or a join refused for missing channel permissions is now logged like every other refusal, with whether the owner bot and how many speakers lack them. Opening the setup wizard is logged with the command used and what the server still has to set up.

### Changed
- **Raid modes have clearer names**: One Caller is now **One shot caller**, Many Callers is **Squad callers** and One↔Many is **Lead and squads**, in every language. The modes work as before. The new names in the `/start` list may take up to an hour to appear.
- **`/start` no longer has a `priority` option**: priority mode is set as the server default in `/setup` and switched for a running raid from `/status`. The option may take up to an hour to disappear, and until then it still works.
- **Voice connections closed with code 4014 or 4022 are kept until Discord says what happened**: Discord also sends these codes when a bot is moved to another channel, so the voice library (disgo 0.21.0) now waits for the move or the removal that follows instead of leaving voice at once. For these codes, `gdc_voice_gateway_close_total` with `reconnect="false"` no longer means the bot left voice.

### Fixed
- **A speaker that recovered from a dropped voice connection no longer drops out again**: the bot was rejoined after 5 s, but its old connection kept trying to reopen, gave up about 30 s after the drop and took the bot out of the channel a second time. Each drop now costs one short outage instead of two.
- **Deleting the caller or manager role no longer leaves the bot bound to it**: with a deleted caller role still set, a raid relayed nobody and `/setup` did not ask for a new role. The bot now forgets a role when it is deleted, including one deleted while the bot was offline, so `/start` asks for a new one.
- **A speaker bot removed from the server no longer keeps its voice channel**: its channel stayed saved, so `/setup` went on showing it. It is now cleared when the bot leaves, and at startup for a bot removed while the bot was offline.
- **The Add Speaker page moves on once the invited bot joins**: it kept showing the invite steps, so the new speaker's channel had to be set from Bind Speakers. It now asks for that channel, with Main Menu and Add Speaker to invite another. Bind Speakers also has an Add Speaker button while a bot can still be invited.

## [0.20.4] - 2026-12-20

### Added
- **Idle stop log says why**: when a raid stops by itself, the log now names the reason (no caller, callers muted, nobody listening, callers silent) with how many callers and listeners the bot saw and when it last heard a caller.
- **Audio jitter by voice region**: the metrics for frame arrival spacing and frames lost to jitter now carry the Discord voice region of the receiving bot, so loss can be traced to a far-away voice server. Dashboards that sum these metrics are unaffected.

### Changed
- **`OTEL_METRIC_EXPORT_INTERVAL` sets how often metrics are sent**: the default is now 60 s instead of a fixed 15 s. Set it to `15000` to keep the old rate, which dashboard panels with one-minute windows need.

### Fixed
- **Raids start faster in modes where speakers do not capture**: the owner bot waited until every speaker was server-deafened, and those requests queue on Discord's per-server rate limit, so a start could take up to 4 s longer than the joins themselves. Speakers are now deafened in the background once they are in their channel.

## [0.20.3] - 2026-12-13

### Added
- **CPU profiles per server**: raid and rejoin work is tagged with the server ID in CPU profiles, so the cost of each server's raids can be compared.

### Fixed
- **A replaced speaker connection no longer comes back**: after a Discord outage, a speaker bot's old connection could reconnect next to its replacement and stay open until the next restart.

## [0.20.2] - 2026-12-12

### Fixed
- **Shutdown can no longer hang and lose the last setup change**: if a Discord request was still running when the bot was stopped, shutdown waited forever and the process was killed before the store was saved. Shutdown now finishes within 25 s, under the usual 30 s before an orchestrator kills the process.

### Changed
- **Rejoin log shows the voice connection state**: the line logged when a speaker rejoins its channel now says whether it was still connected there.

## [0.20.1] - 2026-12-10

### Fixed
- **Speakers come back after a dropped voice connection within seconds**: when a bot's voice connection dropped and Discord never answered the reconnect, the bot stayed silent for about 30 s until Discord reported it out of voice. It is now rejoined after 5 s. The rejoin metric counts these with reason `voice_lost`.
- **Priority buttons show whether priority mode is on**: the `/status` switch and the `/setup` default button now name the current state before the action, such as "Priority: ON · turn off", and `/status` shows "Priority mode: off" while a raid runs without it. Before, a button labelled with its action alone read like the state.
- **Removing the bot deletes the server's setup**: when the owner bot is removed from a server, its stored roles, channel bindings, relay code, language and defaults are deleted, as the privacy policy says. Before, they stayed in the store file. Inviting the bot again starts from a fresh setup.

## [0.20.0] - 2026-12-09

### Added
- **Setup wizard and one-click fixes**: on a server that cannot start a raid yet, `/setup` and `/start` walk an administrator through the caller role, the shot caller's channel and a first speaker bot, then start a first raid. Refusals that setup can fix offer the fix in the reply, with a Guide button when `SETUP_GUIDE_URL` is set.
- **Caller modes explain themselves**: each choice of `/start mode:` now says who is heard where. Discord can take up to an hour to show the new names.
- **Desktop-only note beside the priority switch**: `/setup`, `/status` and the raid start reply now say that priority keybinds exist only in Discord's desktop app, so callers on a phone are not relayed in priority mode.
- **Mixed audio can follow the channel's bitrate**: when two or more callers are mixed, the mix is encoded at the voice channel's bitrate, up to `MIXER_MAX_BITRATE`. The default cap is `64000`, the old fixed rate, so nothing changes until it is raised. With `128000`, channels on boosted servers sound as good as Discord allows. A single caller is still relayed untouched.
- **Mixed bitrate metric**: `gdc.mixer.encoded.bytes.total` counts the bytes each guild's mixers encode, so the bitrate mixes actually go out at shows in Grafana.

### Changed
- **Dependencies**: Go dependencies updated to their latest versions.

### Fixed
- **Joining with a code says when the owner channel is missing**: the reply named a failed join instead of the missing channel.

## [0.19.2] - 2026-12-07

### Changed
- **Joining with a code needs no speaker bot**: a server joining another server's raid with a code can now relay through the owner bot's channel alone, so it no longer has to invite a speaker bot and bind it to an unused channel.
- **Fewer Discord requests after a restart**: preparing each server at startup now looks up each speaker bot once instead of twice. That halves the burst of requests and the "rate limit exceeded" warnings that followed every restart.

## [0.19.1] - 2026-12-06

### Added
- **Stop button**: the start message, the message after joining another server's raid with a code, and a manager's `/status` during a raid have a Stop button that ends the raid without typing `/stop`. The join message also gets the Status button.

### Changed
- **Priority mode text**: the `/start` option, the start message and `/status` now recommend Discord's Voice Activity Priority key, with Push to Talk (Priority) as the alternative. Callers no longer need the Push to Talk input mode. The new option text may take up to an hour to appear.
- **Bots are never relayed**: `/setup` → Bind Roles and the "no capture role" message now say that bots are never relayed, even with the capture role, so a music or TTS bot given the role no longer looks like a broken raid.

### Fixed
- **Status button piling up messages**: the Status button now refreshes the message it is on instead of posting a new one on every click.
- **"Speaker removed" log for bots that were never speakers**: the line now appears only when one of the server's speaker bots leaves, not when any other bot does.

## [0.19.0] - 2026-12-05

### Added
- **Priority mode**: callers are relayed only while they hold Discord's Push to Talk (Priority) key.
  - `/setup` has a server default, off unless set.
  - `/start priority:` overrides the default for one raid. The new option may take up to an hour to appear.
  - Managers can switch it for the running raid from `/status`; the default stays as it is.
  - Callers need Discord's Push to Talk input mode: with Voice Activity nothing is relayed unless the key is pressed before speaking, and phones have no priority key.
  - `/start` and `/status` warn, naming the role, when the capture role lacks Discord's Priority Speaker permission.
  - New metrics: `gdc_session_priority_mode`, whether each running raid is in priority mode, and `gdc_session_priority_check_total`, whether the capture role had Priority Speaker when each raid started.
- **Six new languages**: the bot now speaks 15.
  - Added Italian, Japanese, Korean, Chinese (Simplified and Traditional), Ukrainian and Vietnamese.
  - Translations are machine-made; report mistakes with the "Translation fix" issue form.
  - New command text may take up to an hour to appear.

### Changed
- **Dependencies**: Go dependencies updated to their latest versions.

## [0.18.4] - 2026-11-30

### Fixed
- **Choppy audio in speaker channels when two callers talk at once in "one to many" mode**: speakers now play one mix of the callers instead of their interleaved streams, half of which were dropped.
- **Warning at the end of a raid when a speaker's channel was deleted during it**: the raid stops managing that bot's server-deafen once its channel is gone, instead of trying to undeafen a bot Discord has already disconnected. The flag clears on the bot's next join.
- **Dropped-frame counts inflated by speaker channels nobody is in**: with a single caller, in any mode, audio is no longer sent to a speaker whose channel is empty or was deleted during the raid, so `gdc_fanout_frames_dropped_total` stops counting frames no one could hear. A speaker starts receiving audio again as soon as someone joins its channel.

## [0.18.3] - 2026-11-29

### Added
- **Logs say why a speaker bot rejoined its channel during a raid, and how long it took**: the bot left voice, was moved, its encryption stalled, or its gateway started a new session.
- **Metrics for bot rejoins and voice disconnects**: `gdc_voice_rejoin_duration_seconds` counts each rejoin by reason and outcome, and `gdc_voice_gateway_close_total` counts voice connection closes by Discord close code, which tells a member disconnecting a bot apart from Discord dropping it.

## [0.18.2] - 2026-11-26

### Added
- **Trace span for each undeafen at the end of a raid** (`voice.deaf.undeafen`): shows how long each one took and why it failed.

### Changed
- **Undeafening at the end of a raid is capped at 30 s in total**: if Discord stops answering, bots not reached stay deafened until the next capture raid, a warning says how many, and the server can start a new raid sooner.

### Fixed
- **Speaker bots left server-deafened after a raid**: one slow undeafen request at the end of a raid no longer makes every other bot's undeafen fail with it.
- **A speaker bot could stay in its channel after a raid**: a slow undeafen at the end of a raid no longer uses up the time the bot has to leave voice.

## [0.18.1] - 2026-11-25

### Changed
- **Dependencies**: Go dependencies updated to their latest versions.
- **`gdc_opus_allow_user_duration_milliseconds` removed**: the caller-role check it timed runs once per member per raid and always took under 1 ms.

### Fixed
- **Idle raids kept running while callers sat in voice without speaking**: a raid now stops after `SESSION_IDLE_TIMEOUT` when no caller speaks, even if callers stay in the channel.
- **A raid with nobody in the speaker channels stayed up**: someone sitting in the caller's own channel, or a second caller there, no longer counts as the audience; only people in a channel a bot plays into keep the raid alive.

## [0.18.0] - 2026-11-22

### Changed
- **Slash commands registered for the whole app**: the commands are now global instead of per server, so the Discord app directory can list them, and they no longer appear in DMs with the bot. A change to a command's text may take a while to reach every server.
- **godave from upstream**: the godave binding now comes from its own master instead of a fork, since the fix the fork carried has been merged there.
- **`gdc_bot_online` merged into `gdc_discord_guild`**: the guild metric's value is now the server's bot count instead of `1`, and `gdc_bot_online` is gone; read the count from `gdc_discord_guild`.
- **Bot verification metrics merged into `gdc_discord_bot`**: its value is now the bot's server count, and the verification state is carried as the `verified`, `verification_blocked` and `members_intent` labels; `gdc_bot_verified`, `gdc_bot_guilds`, `gdc_bot_members_intent` and `gdc_bot_verification_blocked` are gone.
- **`gdc_command_total` removed**: it always equalled `gdc_command_duration_seconds_count`; use that for completed commands.
- **`gdc_voice_sessions_active` removed**: `gdc_session_mode` summed over `mode` gives the same count.
- **Fewer DAVE decrypt metrics**: `gdc_dave_decrypt_position_total` is gone, and `gdc_dave_decrypt_duration_milliseconds` has 5 buckets instead of 12.

### Fixed
- **Joining a relay before the host started gave no reason**: `/start` with a code that has no running raid now says so and asks the host to `/start` first, instead of a bare "Failed to join".
- **`/setup` could change a raid that was still starting**: channels, the caller role and the relay code are now locked from `/start` on, not only once every bot has joined.
- **Choppy audio from callers on a distant voice server**: when a caller's audio arrives in bursts, their mixer input now grows to hold them instead of dropping a frame per burst, and shrinks back once the bursts stop. One guild lost about 10% of its callers' audio this way.
- **Garbage collection ran every 15 seconds regardless of `GOGC`**: the profiler forced a collection before each heap profile upload. It no longer does, so collections and their pauses are now about 8× rarer.
- **Caller count included channels nobody relays**: the callers metric now counts only the channels a raid captures, so a one-caller raid no longer counts listeners with the caller role in the speaker channels.

## [0.17.0] - 2026-11-20

### Added
- **Speaker counts at start and in `/status`**: `/start` now says how many of the ready speakers joined their channels, the start log records the same numbers, and `/status` lists the owner bot and the speakers together with their channels, with how many are ready, disabled or have no bound channel.
- **Status button on the start message**: one click shows the current status.
- **`/status` for the capture role**: members with the capture role can now run it. The relay code stays visible to managers only.
- **Encryption stall diagnostics**: the warning logged when a bot's outbound voice encryption stalls now lists the encryption handshake steps that led up to it.
- **Voice join diagnostics**: traces of a bot joining voice now show each step of the handshake it reached, so a join that times out shows where it stopped.
- **Bot join time metric**: `gdc_voice_bot_join_duration_seconds` shows how long the owner and each speaker take to get into their channel after a raid starts.

### Changed
- **libdave 1.3.0**: the voice encryption library moves from v1.2.2 to v1.3.0, with the godave binding taken from a fork of its unreleased master until the next godave release.
- **Setup menu**: the "Speaker Setup" title line is gone from the main menu, since Discord already shows which command opened it.
- **Dependencies**: Go dependencies updated to their latest versions.

### Fixed
- **Memory grew with every user who joined voice**: the decryptor created for each user was never freed.
- **Resetting the relay code piled up messages**: the button now refreshes the setup menu in place, with the new code on the Ally Code line and a short notice below, instead of posting a new message on every click.
- **A speaker that was reconnecting at start sat out the whole raid**: `/start` now waits up to 3 s for it to come back. Speakers left out because they are disabled or have no bound channel are now logged.
- **`/stop` during a start was reported as a failed start**: `/start` now answers that the raid was stopped, and the log no longer blames the speaker channel setup. Joining a relay session by code was even reported as successful when the stop landed while the owner bot was joining.
- **Some bots failed to join their voice channel**: a join that Discord never completes is now retried once, so a bot that hit it on the first try usually joins instead of being left out of the raid.

## [0.16.0] - 2026-11-16

### Added
- **CPU scheduling and GC pause metrics**: `gdc_sched_latency_over_total` and `gdc_gc_pause_duration_milliseconds` tell CPU starvation or GC from slow work in a late mixer tick.

### Fixed
- **Garbled audio when two other servers talked at once**: in a relay of three or more servers their audio is now kept apart and mixed instead of decoded as one stream. A listener-only server also hears the other guests in many-callers mode.
- **Raids that nobody could hear never timed out**: the idle timeout now counts only callers who are not muted, and only while someone else is in the session's channels. A raid shared with another server keeps the old rule.
- **Audio glitches**: five or more loud callers no longer wrap and click, and an oversized voice frame is refused instead of played cut short.
- **A caller's voice could be lost to racing updates**: simultaneous joins, role grants during startup and updates running as a raid stops no longer leave a caller off or audio paths behind.
- **Failed or overlapping starts and stops left things behind**: the owner bot and speakers now leave cleanly, a failed guest join reports its error, and a `/start` during a stop is refused.
- **Invalid setups are refused up front**: a speaker in the owner's channel, and rebinding channels during a raid.
- **Speaker bots that went offline or reconnected badly**: an offline speaker is replaced after two minutes, and failed or doubled reconnects no longer leak connections.
- **Speaker order and duplicates**: order no longer depends on token numbering (`_1` against `_01`), and a token set twice is used once.
- **Bindings file edge cases**: a change made while shutting down is no longer lost, and a repeated relay code gets a new one.
- **Failure replies showed internal error text**: it is logged instead.
- **Memory grew with every speaker over time**: per-speaker counters are now released when a connection closes.
- **Crash reasons and final telemetry were lost**: telemetry now flushes on a crash, each signal gets its own time, and a failed setup leaves no exporters running.
- **Command duration histogram could not tell fast from slow**: `gdc_command_duration_seconds` now has buckets at 1, 3 and 5 s, around Discord's 3 s deadline.
- **Frame-drop counts on speakers nobody hears**: a speaker alone in its channel no longer shows drops in `gdc_fanout_frames_dropped_total`.

### Changed
- **Lower CPU during a raid**: idle mixers no longer wake 50 times a second, and per-frame work is cheaper.
- **Dependencies**: Go dependencies updated to their latest versions.
- **`gdc_bot_online` is one series per server**: it now holds the bot count and the `user_id` label is gone; use `sum by (guild_id)` where you used `count by (guild_id)`.
- **Mixer tick metrics skip paused mixers**: `gdc_mixer_tick_duration_milliseconds` and `gdc_mixer_tick_lateness_milliseconds` are recorded only while a mixer runs.

## [0.15.0] - 2026-11-09

### Added
- **DAVE decrypt duration**: `gdc_dave_decrypt_duration_milliseconds` times each frame decryption, to tell a stall inside decryption from frames that were already late when they arrived.
- **Ally code reset**: `/setup` has a "Reset Ally Code" button that replaces the server's relay code with a new one, so a code that leaked can be retired. It is refused while a raid is running.

### Fixed
- **Other servers' names rendered as formatting in `/status`**: a server's name is shown as plain text, so a connected server can no longer name itself as a link or mention to dress up a message the host's managers read.
- **Command traces carried the invoking user's ID**: the trace of each slash command no longer records who ran it, matching the privacy page's promise that telemetry names no member.
- **Malformed relay codes reached the join logic**: `/start code:` now rejects anything that is not an 8-character relay code (case and surrounding spaces are forgiven) before it is logged or looked up.
- **Setup accepted speakers the server never registered**: binding a channel to a speaker ID that is not one of the server's speakers is refused.
- **Relay code written to logs and traces**: the code that lets a server join someone else's raid is no longer logged or attached to traces, and a failed join no longer echoes it into the logs. Anyone who could read the telemetry could previously attach to a live raid.
- **Unlimited guesses at a relay code**: a server that enters five wrong relay codes in ten minutes is locked out of joining for the rest of that window, and gets a message saying so. A correct code is refused during the lockout too, so it can't be used to tell a right guess from a wrong one.
- **Setup panel open to the manager role and to stale panels**: `/setup` now needs the Administrator permission, and every setup button and menu checks it again on each click, so a member who loses the permission can no longer keep using a panel they already opened. The manager role still starts and stops raids, but no longer opens `/setup`.
- **`@everyone` and bot-managed roles bindable as capture or manager role**: the role pickers in `/setup` now refuse them, since binding `@everyone` would hand the manager commands, or the relay, to every member.
- **First raid after a restart missing from session counts**: a guild's session start and stop counters now begin at zero, so Prometheus counts its first raid. Before, a guild with one raid since the last restart showed no sessions.
- **Gateway latency dipping to about −41 s**: `gdc_bot_gateway_latency_milliseconds` is no longer reported while a heartbeat is waiting for its reply, which made averages meaningless. The gateway latency panels ignore non-positive values.
- **Docker build without libdave**: the image build now stops with a clear message when libdave failed to install.

### Changed
- **`/status` is manager-only**: it needs Manage Server or the manager role, like `/start` and `/stop`, because it shows the relay code.
- **Dependencies**: Go dependencies updated to their latest versions.

## [0.14.1] - 2026-11-07

### Fixed
- **Gateway re-identify loop burning the daily IDENTIFY budget**: owner and speaker gateways now wait longer between IDENTIFYs while the session keeps being invalidated (1 s, 2 s, 4 s, up to 5 min), instead of reconnecting every second and getting the bot token reset after 1,000 in a day.
- **Owner missing from the bot metrics**: the owner bot is registered as soon as it is built, not after its first READY. A late READY used to leave it out of `gdc_discord_bot` and the gateway latency series until the next restart.

## [0.14.0] - 2026-11-07

### Added
- **Gateway re-identify counter**: `gdc_gateway_ready_total` counts the owner bot's READY events, so a reconnect loop shows up before Discord resets the token.
- **Lost frames per source**: `gdc_opus_source_frames_lost_total` counts each frame lost to a full mixer input once, however many channels it goes to; the dropped-frames metric counts each channel separately.
- **Alone-bot unsent frames**: `gdc_dave_encrypt_total` counts frames discarded while a speaker is alone in its channel as `outcome="unsent_alone"`, apart from failures.

### Fixed
- **Reconnect loop flooding Discord's API**: when the owner gateway re-identifies repeatedly, guild seeding is skipped until it settles instead of re-fetching every server's channels on each reconnect.

### Changed
- **Smaller owner bot invite**: the owner bot no longer asks for Add Reactions, Send Messages, Send TTS Messages or Send Voice Messages, which it never used. Servers that already installed it keep their current permissions; only new installs get the smaller set.
- **Dependencies**: Go dependencies updated to their latest versions.

## [0.13.1] - 2026-11-03

### Added
- **Voice server RTT metric**: `gdc_voice_server_latency_milliseconds` reports the voice websocket heartbeat round trip per bot, guild and region — the network leg audio takes, unlike the gateway latency gauge.

### Fixed
- **Dashboards after the bot leaves a server**: `gdc_bot_online` kept reporting a server the bot had been removed from until the next restart. It now follows the bot's server list, and leaving a server also stops its raid and drops its state.
- **Silent speaker after a gateway reconnect**: a speaker bot whose gateway reconnected with a new session mid-raid stayed silent until Discord expired the old session minutes later. It is now rejoined to its channel as soon as the gateway is back.
- **`/setup` right after a restart**: the Bind Speakers page no longer shows no speakers while startup seeding is still running. `/setup` now seeds the guild it is opened in, and startup seeds several guilds at once instead of one after another.

## [0.13.0] - 2026-11-01

### Added
- **One bot per voice channel**: `/setup` refuses to bind a bot to a channel another bot already uses, and says which one.
- **Deafen Members is required to start**: `/start` and joining a relay session are refused until the owner bot has the permission; the tip after a start now only covers moving the owner bot's role above the speakers'.
- **Third-party licences in the Docker image**: the image now ships the licence texts of every bundled library under `/licenses`.

### Changed
- **License**: changed from Apache-2.0 to the Elastic License 2.0 starting with 0.13.0 — free to use, modify and self-host, but not to offer as a hosted service. Releases up to and including 0.12.3 remain under Apache-2.0.
- **Turkish translation**: rewritten from scratch.
- **libdave v1.2.2**: the Docker image now bundles libdave v1.2.2, up from v1.1.1.

### Fixed
- **Idle raids with no caller**: a raid now auto-stops after the idle timeout when no one with the caller role is in its channels, instead of staying up for as long as any other member sat in them.
- **User IDs in logs**: join and leave voice log lines no longer carry the Discord user ID.

## [0.12.3] - 2026-10-27

### Added
- **Dropped frames per speaker bot**: the dropped-frames metric now shows which speaker bot lost the audio.

### Changed
- **Faster shutdown**: active raids are now stopped in parallel instead of one after another.
- **Quieter profile upload errors**: rejected Pyroscope uploads log a warning at most every 10 minutes.

### Fixed
- **Inflated caller counts**: callers who moved or left voice no longer stay counted for up to five minutes.
- **Needless speaker rejoins**: a speaker bot alone in its channel is no longer rejoined as if its audio had stalled.
- **Relay leak after a raid**: ending a host raid now stops its relay to guest servers.

## [0.12.2] - 2026-10-26

### Added
- **Continuous profiling**: set `PYROSCOPE_ENDPOINT` to push CPU and memory profiles to Pyroscope.
- **Audio delivery metrics**: new metrics show how evenly callers' audio arrives and how much backs up before mixing.

### Fixed
- **Rejoin loops on broken voice encryption**: a speaker whose rejoin does not fix its encryption now waits longer before each retry.
- **Lost settings after a crash**: saved bindings and relay codes are flushed to disk, so they survive a crash or power loss.

## [0.12.1] - 2026-10-25

### Fixed
- **CPU spikes on a stuck voice connection**: a speaker waiting on voice encryption no longer pins a CPU core and slows every bot's heartbeat.
- **Silent speakers**: a speaker whose voice encryption broke now rejoins as soon as it has speech to send, instead of staying silent.

## [0.12.0] - 2026-10-25

### Added
- **Bot verification metrics**: each bot reports its verification status, server count and members-intent state, so the 100-server limit can be alerted on in time.
- **Raid time on the dashboard**: the guild sessions panel shows how long each server spent in raids.
- **Permissions page**: the docs explain what each bot permission is for and the role order the owner bot needs.

### Changed
- **Caller role required**: a raid or a capturing relay session no longer starts until a caller role is set in `/setup`; only members with it are relayed.
- **Fewer permissions requested**: speaker bots ask only for voice permissions, unused ones are dropped, and View Channel is added. Servers that already have the bots keep their current permissions.
- **Voice library updated**: disgo moved to its latest development version.

### Fixed
- **Bot hanging while leaving voice**: a voice encryption update arriving during a leave no longer freezes the bot.
- **Cleanup after forced disconnects**: when Discord drops a voice connection, the bot now releases everything tied to it.

## [0.11.4] - 2026-10-17

### Added
- **Encrypt failure metrics**: outgoing audio that fails to encrypt is counted per bot, so a silent speaker shows up on the dashboard.
- **Decrypt outcomes by talk-spurt position**: shows whether lost frames cluster at the start of speech or are spread throughout.
- **Audio timing metrics**: how late mixer ticks fire and how long copied audio waits in the queue.
- **Build version metric**: the running version is reported alongside other metrics.

## [0.11.3] - 2026-10-14

### Added
- **Process and runtime metrics**: the bot now reports its own CPU, memory (including audio libraries) and Go runtime stats.

### Changed
- **Much lower memory per server**: the bot no longer receives or keeps chat messages and caches only what it uses, so idle servers cost almost nothing.
- **Quieter voice logs**: voice joins and leaves are logged only in servers with an active raid.

### Fixed
- **Speaker bot silent until someone left**: a bot whose outgoing audio stops encrypting now rejoins its channel automatically.
- **Caller count outside raids**: the dashboard counts callers only in servers with an active raid.

## [0.11.2] - 2026-10-10

### Changed
- **Dependencies updated**: Google API libraries refreshed.

### Fixed
- **Voice caller count drifting**: the dashboard's caller count no longer climbs or goes negative over time.
- **Disabled speakers re-enabled on restart**: disabling a speaker in `/setup` now persists across restarts.
- **Raids stalled by deleted channels**: speakers bound to a deleted voice channel are skipped and unbound instead of delaying every raid.

## [0.11.1] - 2026-10-03

### Added
- **Privacy policy and terms of service**: published on the project site, as required for bot listings and Discord app verification.
- **Voice region on the dashboard**: the region each connection landed on is shown, and latency can be filtered by it.

### Changed
- **Decrypt metrics no longer identify speakers**: the per-speaker breakdown is replaced by counts of how many speakers decrypt cleanly, partly, or not at all.
- **OpenTelemetry dependencies updated**.

## [0.11.0] - 2026-09-29

### Added
- **Voice region metric**: reports which Discord voice region each bot's connection landed on.

### Changed
- **Go 1.27**: toolchain updated, modules refreshed, and the CI actions moved to their latest versions.
- **Decrypt metric gained a dropped outcome**: frames discarded because their sender could not be decrypted are counted separately.
- **Security scan in the build**: the image build now runs a Go security scanner and fails on any finding.

### Fixed
- **Two `/start` commands at once**: a second start no longer tears down the raid the first one was still building.
- **`/stop` during startup**: stopping a raid that is still starting now aborts it instead of being ignored.
- **Voice joins that Discord never answers**: the attempt is now bounded and the half-open connection released, instead of parking the bot for the rest of the session.
- **Audio from senders Discord has not announced**: those frames are no longer turned into silence or relayed as garbage.
- **Speaker deafening during an in-flight change**: a state the router asked for mid-change is no longer lost.
- **Repeated deafen attempts**: a change Discord keeps rejecting is no longer re-issued on every recompute.
- **Reconnect retry never running**: the second join attempt after a failed reconnect now has time to happen.
- **Decrypt counters resetting early**: a sender's counters survive until the last connection using them drops.
- **Garbled audio with two speakers in one channel**: they no longer share a single frame buffer and overwrite each other's audio.
- **Glitch when someone joined or left a channel**: a mixed frame and a raw packet could reach listeners in the same tick, decoded as two interleaved streams.
- **Crash on a voice server update after leaving a channel**: the reconnect is now refused instead of taking the process down.

## [0.10.2] - 2026-09-28

### Added
- **Per-caller decrypt metric**: a new counter breaks encrypted-voice decrypt outcomes down by the caller whose audio failed, separating one bad sender from a general loss rate.
- **`VOICE_LOG_LEVEL` setting**: controls the voice layer's own logs separately from the app log level.

### Changed
- **Voice-layer logs off by default**: the noisy per-packet voice logs no longer appear unless `VOICE_LOG_LEVEL` is raised.
- **Docs site moved to a custom domain**.

## [0.10.1] - 2026-09-27

### Added
- **Startup tracing for voice sessions**: traces now break down the seconds between `/start` and the first audio frame into each Discord round trip.
- **Command start counter**: a new metric counts slash commands entering their handler, so handlers that never return show up as a gap against the completion counter.

### Changed
- **Finer pipeline latency buckets**: the mixer latency histogram now has buckets matched to the real 20–60 ms range.
- **Dependency updates**: gRPC, grpc-gateway, and genproto bumped to latest.

### Fixed
- **Runaway error logs after an idle session ends**: an auto-stopped session left its owner audio sender running against a closed provider, logging 50 errors a second for the life of the process.
- **Misconfigured speakers going unreported on the first `/start`**: the permission checks ran before the server was registered and passed silently after a restart.

## [0.10.0] - 2026-09-09

> **Existing servers: grant Deafen Members.** Discord does not grant new permissions retroactively, so the new audio optimisation stays off until you act. Without it each speaker bot decrypts and discards ~50 voice packets per second for every person talking in its channel. Two ways to fix it:
>
> 1. **Add the permission manually** — tick **Deafen Members** on the owner bot's role in **Server Settings → Roles**.
> 2. **Re-invite the bot** — use the updated link in the README, which already includes it.
>
> Either way, also drag the owner bot's role above the speaker bots' roles; Discord needs both. `/start` reminds you meanwhile.

### Changed
- **Speaker bots stop receiving audio they would discard**: a bot now hears Discord only while someone with the caller role is in its channel, cutting CPU and network use.
- **Owner bot invite requests Deafen Members**: required for the above, and flagged in the `/start` reply while a server is missing it.
- **Clearer speaker gauge**: the active-session speaker count now states that it includes the owner bot alongside pool speakers.

### Fixed
- **Runaway error logs from a dropped speaker connection**: an audio sender left running after its voice connection closed could log an error every 20 ms indefinitely and spike CPU.

## [0.9.7] - 2026-08-27

### Added
- **New dashboard panels**: track active guilds and voice callers.

### Changed
- **More accurate voice caller counts on guild connect**: reads from the connection payload instead of the member cache, which could still be empty right after connecting.

### Fixed
- **Turkish slash commands not registering**: fixed oversized command descriptions and aligned several Turkish translations closer to the English original.

## [0.9.6] - 2026-08-26

### Added
- **Turkish language support**: the bot's slash commands, setup UI, and status messages can now be displayed in Turkish. Thanks to first-time contributor @hasanunlukilinc for this! ([#54](https://github.com/sealbro/go-discord-caller/pull/54))
- **Raid mode dashboard tracking**: monitoring now shows which audio mode (One Caller / Many Callers / One↔Many) each active voice raid is running, per server.

### Changed
- **Clearer voice diagnostics logs**: log lines from the voice layer are now tagged with the bot they came from, so an issue with one bot's voice connection can be told apart from another's instead of looking identical in the logs.

## [0.9.5] - 2026-08-22

### Fixed
- **Listeners going silent a few seconds into a raid**: with two or more people talking, a pause longer than five seconds cut the audio for good. It now resumes on its own.
- **Guest servers losing the host's audio after a quiet spell** ([#51](https://github.com/sealbro/go-discord-caller/issues/51)): a lull could permanently cut audio to the guest server while the host still heard the guest.
- **Bot crashing when a speaker failed to join**: a speaker timing out on its voice channel could take the whole bot down, along with every other server's session.
- **Unhelpful error when joining a relay code on an unconfigured server**: the failure blamed offline bots; it now points to `/setup` → **Bind Speakers**.
- **Wrong caller counts on the dashboards**: channel moves went uncounted, so the figures drifted down over time. Restart once after upgrading to clear existing drift.
- **Missing and broken monitoring panels**: gateway latency could fail on bots still starting up, and the speaker reconnect panels showed "No data" instead of zero.

### Changed
- **Pinned away from known-bad library versions**: excluded three Discord library releases that caused bots to drop and reconnect repeatedly.
- **Dependency refresh**: updated gRPC and related Go modules; no change in behaviour.

## [0.9.4] - 2026-08-15

### Fixed
- **No slash commands after inviting the bot to a new server** ([#46](https://github.com/sealbro/go-discord-caller/issues/46)): commands were only registered for servers the bot was already in when it started, so a freshly invited server saw a bot with no commands at all until the operator restarted it. Commands are now registered as soon as the bot joins.

### Changed
- **Dependency refresh**: updated the OpenTelemetry stack and related Go modules to current versions; no change in behaviour for operators.

## [0.9.3] - 2026-08-13

### Fixed
- **Speakers going silent part-way through a session**: when a bot's voice connection quietly re-established itself in the background, the bot stayed sitting in its channel but stopped both capturing and playing audio, with nothing in the logs to show for it — the only way back was to move the bot out of the channel and in again. Audio is now restored automatically when this happens, and because the bot never leaves the channel there is no join/leave sound: listeners hear a short gap instead of permanent silence.
- **Leftover connections after a failed join**: if a speaker timed out joining its channel, the half-finished connection was left behind and could be picked up by the next raid, which then started in a broken state. Failed joins are now cleaned up properly.

### Changed
- **Voice diagnostics reach the logs**: warnings from the voice layer, including connection drops and their close codes, were previously discarded outright. They are now exported at warning level, so audio outages leave a trace that can be investigated.

## [0.9.2] - 2026-08-01

### Changed
- **Presence-based idle detection**: a voice raid now auto-stops based on whether its channels still have real (non-bot) users connected, instead of inferring silence from mixer audio activity — so forgotten raids shut down reliably even when audio was still being relayed to an empty room. The `SESSION_IDLE_TIMEOUT` setting and default (`10m`) are unchanged.
- **Owner bot on the latency dashboards**: the owner/caller bot's gateway round-trip time is now reported alongside the speaker pool, and the online-bots panel labels bots by name rather than raw ID.
- **Dependency refresh**: updated Go modules (Opus binding, gRPC) to current versions.

## [0.9.1] - 2026-06-21

### Changed
- **Dependency refresh**: updated Go modules to current versions.

### Fixed
- **Voice processing data races**: concurrent access to the member cache during audio capture is now mutex-guarded, eliminating intermittent races that could surface under the race detector and during fast caller churn.
- **Session idle timeout reliability**: the idle watcher now uses a dedicated idle probe to detect silence, so forgotten raids auto-stop dependably instead of occasionally lingering.

## [0.9.0] - 2026-06-16

### Added
- **Auto-routing for voice channels**: each captured channel now flips between raw-Opus copy and decoded-mix modes based on the live count of role-bearing callers. One-caller channels skip the mixer entirely (lower CPU and audio latency), while channels with two or more callers continue to mix cleanly. Transitions follow voice join/leave/move and role changes with a short debounce so bursts of events do not thrash the pipeline.
- **Route-transition metric**: new counter `gdc.session.route_transitions.total` (labels: `guild_id`, `from`, `to`) lets dashboards spot stuck or thrashing routes per guild.

### Changed
- **Lower-latency mixer and provider**: the mixer tick now reads its inputs from a lock-free snapshot, and the voice provider hard-drains when the playback queue runs deep — cutting tail latency and avoiding the slow-consumer fallback under burst load.
- **Auto-router replaces the manual pause/resume path**: all voice and member events fan into a single debounced re-evaluation, so per-channel mixer pause/resume and copy↔mix transitions stay coherent even under fast caller churn.
- **Internal restructure into `router` and `pipeline` sub-packages**: voice-raid wiring split out of `manager/` into focused packages. Behaviour unchanged; integrators that imported the unexported pipeline types must move to the new exported `pipeline.Params` / `pipeline.HostFor` / `pipeline.GuestFor` surface.

### Fixed
- **"Robo voice" with two or more users in the same channel**: the receiver shared one Opus decoder across all speakers, so its state ping-ponged between users and corrupted the decoded PCM. Each speaker now has its own decoder.
- **Mixer clock drift**: the per-tick timer fell behind Discord's 50 Hz cadence, filled the per-source ring, and dropped frames. The tick now advances against an absolute wallclock deadline.
- **Mixer re-encode quality**: switched to `hraban.AppAudio`, raised bitrate 48→64 kbps and complexity 5→8, disabled DTX, and pre-attenuated the PCM sum by 1/√N — removes clip-and-distort when multiple speakers peak together.

## [0.8.2] - 2026-06-09

### Added
- **Session idle timeout**: voice raids now auto-stop after a configurable period of continuous silence, freeing speaker bots when a session is forgotten. Tunable via `SESSION_IDLE_TIMEOUT` (default `10m`; set `0` to disable).
- **Paused-frame diagnostics**: new metrics track how often mixers and per-source buffers stay paused, making it easier to spot stuck or under-running channels in dashboards.

### Changed
- **Voice connection pipeline streamlined**: legacy capture channels removed and buffer handling reworked, reducing internal hops between receiver and provider for lower audio latency.
- **Go 1.26.4 + dependency refresh**: toolchain updated and indirect deps bumped.
- **Clearer onboarding docs**: README now spells out the owner-bot invitation flow step by step.

### Fixed
- **Speaker reconnect race after admin-move**: when an admin dragged a speaker bot to a different voice channel, the owner-driven reconnect could race the speaker bot's own gateway listener and end up opening to the wrong channel, timing the reconnect out. The reconnect now briefly waits for the speaker's own listener to acknowledge the move before tearing down the old voice connection, so audio resumes within a few seconds.

## [0.8.1] - 2026-05-25

### Added
- **Mixer idle-pause**: mixers auto-pause after 5 s of silence and resume when audio arrives, saving CPU in quiet channels
- **Provider/receiver middleware**: voice provider and receiver pipelines now accept middleware hooks for future use (recording, transcription, etc.)

### Changed
- **Lower audio latency**: mixer inputs replaced with ring buffers polled each tick; worst-case queue depth drops from ~100 ms to ≤ 60 ms
- **Go 1.26.3 + multi-arch Docker**: toolchain updated; Docker release images now build for `linux/amd64` and `linux/arm64`

## [0.8.0] - 2026-05-24

### Added
- **Multi-language support (7 locales)**: every user-facing string — slash command descriptions, ephemeral responses, status output, raid mode labels, and `/setup` UI — is now translated into English, Russian, Spanish, German, French, Brazilian Portuguese, and Polish. CLDR plural forms handle Russian and Polish noun declension. Translations are embedded into the binary via `go:embed`, so no runtime files are required
- **Per-guild language pin via `/setup`**: server admins can pin the bot's response language from a dropdown on the main setup page; the choice is persisted in the YAML store. Falls back to each user's Discord client locale when unpinned, and to English when the user's client locale is not in the bundle
- **i18n test guards**: a bundle parity test fails CI if any non-English locale file is missing a key from `en.yaml`; a Discord-limits test validates that every command/option/choice name and description (across all locales) fits Discord's documented length limits — catches translation overruns before they reach Discord's command sync

### Changed
- **`Status.String()` → `Status.Render(loc)` and `RaidMode.Pretty()` → `Pretty(loc)`**: both renderers now take an `i18n.Translator` so status output and mode labels render in the active locale; passing `nil` falls back to English (used for logs and tests). Slash command descriptions also gain `DescriptionLocalizations` so Discord renders them per user automatically
- **`bot.Commands` global → `BuildCommands(bundle)` factory**: the slash command list is now built at runtime from the i18n bundle so localizations stay in lockstep with the YAML files

### Removed
- **`/bind-role` and `/bind-manager-role` slash commands**: these duplicated functionality already covered by the `/setup` → "Bind Roles" sub-page, where role-select menus are pre-filled with the current binding. The interactive flow remains the only way to bind roles, removing the unused `omit` dependency and 42 dead translation strings (6 keys × 7 locales)

## [0.7.5] - 2026-05-09

### Added
- **Tests**: integration tests for all modes, unit tests for `YAMLStore`, `RaidMode`, `Mixer`, and `bot` install-URL helpers; `Makefile` with `test`, `test-race`, and `bench` targets

### Changed
- **Mixer audio quality improved**: relay bitrate raised from 16 Kbps to 48 Kbps and encoder complexity increased from 3 to 5 — relay audio is noticeably cleaner in multi-source sessions with only modest additional CPU cost

### Fixed
- **Opus buffer data race in multi-target fanout**: `VoiceReceiver.dispatchFanout` previously shared a single pooled buffer across all fanout targets; each `VoiceProvider` would independently call `PutEncodedFrame`, causing double-returns to the pool and potential data races under concurrent sends — each target now receives its own copy of the buffer

## [0.7.4] - 2026-05-01

### Changed
- **`GuildMetrics` consolidates per-guild metric handles**: a single `Metrics.ForGuild(ctx, guildID)` call now produces a `GuildMetrics` value that carries the baked-in guild ID, OpusRecorder, and FrameDropper factories — removing the repeated `Opus.For(guildID).WithDrop(...)` construction at every pipeline call site and cutting per-session allocation overhead
- **Inline fanout replaces per-source goroutines**: Opus frames are now dispatched to mixer inputs directly inside `ReceiveOpusFrame` on disgo's UDP read goroutine via `FanoutHandle`, eliminating the dedicated per-source decode goroutines and one buffered-channel hop that previously sat between receiver and mixers — lowers end-to-end audio latency
- **Mixer output channel replaced by sink callback**: mixer output is now a sink callback function instead of a buffered `chan []byte`, removing an additional channel hop between the mixer and `VoiceProvider`
- **Grafana dashboard queries include `guild_id`**: all panel metric expressions now filter and group by `guild_id`, enabling per-guild breakdown in the Grafana dashboard

## [0.7.3] - 2026-04-27

### Added
- **`AllowFilter` permission cache**: per-user allow decisions are cached in a `sync.Map` and updated from `VOICE_STATE_UPDATE` / `onGuildMemberUpdate` events; the hot path performs a single atomic load instead of a disgo cache mutex read on every Opus frame
- **Voice pipeline metrics** (`gdc.opus.*`, `gdc.mixer.*`): OTel histograms for `ReceiveOpusFrame` duration, `ProvideOpusFrame` drain path, `allowUser` filter latency, mixer tick duration, and end-to-end pipeline latency; all instruments carry a pre-baked `guild_id` attribute to keep cardinality bounded
- **Voice raid pipeline topologies**: `voice_raid_pipeline.go` introduces explicit pipeline builders for `OneCaller`, `OneManyGuildCaller`, and `OneManyAllyCaller` topologies; each topology is wired at session start rather than decided per-frame, reducing branching on the audio hot path
- **Bot voice channel movement detection**: owner and speaker bots now detect when Discord moves them to a different channel mid-session and reconnect automatically, preventing silent audio loss

### Changed
- **Async metrics recording in `VoiceReceiver`**: `RecordReceive` is no longer called inline on the Opus hot path; duration samples are sent non-blocking to a buffered `chan float64` and drained by a background goroutine — eliminates OTel histogram mutex contention as a source of multi-millisecond latency spikes
- **Pool buffers use fixed-size array pointers**: `recvFramePool`, `encodedFramePool`, and `pcmPool` now store `*[N]T` instead of `*[]T`; each pool miss is one heap allocation instead of two (backing array + slice header), and `PutEncodedFrame` / `PutPCM` avoid escaping the slice header to the heap on every return
- **`MixerMetrics` replaced by `OpusMetrics`**: metrics are now created once per session with the guild ID pre-baked via `OpusMetrics.For(guildID)`, removing per-call attribute allocation from every `Record` call
- **`mixerOutputBuf` reduced from 10 to 5**: output channel depth lowered to 100 ms; together with the drain-on-threshold logic in `VoiceProvider` this keeps end-to-end audio latency tighter

### Fixed
- **Only caller audio relayed to guest guilds**: speaker bot audio was incorrectly included in the inter-guild relay stream; relay mixer now receives frames exclusively from the owner capture path
- **`gdc_fanout_frames_dropped_total` and `gdc_discord_guild` metrics**: counters were not wired up to their instruments correctly and reported zero; label sets and registration now match the instruments
- **Reconnect logic used stale context**: `FrameDroppers` and metrics recorders were rebuilt with a cancelled context on reconnect; they now receive the live session context so cleanup fires correctly on next stop
- **Buffer management for encoded frames**: `PutEncodedFrame` now correctly identifies and returns both `encodedFrameCap` and `recvFrameCap` buffers to their respective pools; previously some buffers were silently dropped, reducing pool hit rate under load

## [0.7.2] - 2026-04-25

### Added
- **Bot channel access check before raid start**: `/start` now verifies that every enabled, bound bot has `ViewChannel + Connect + Speak` permissions in its target channel before connecting; a formatted warning message listing the offending bot and channel is sent and the raid is aborted if any permission is missing
- **Startup cache warmup per guild**: channels and bot members (owner + all pool speakers) are fetched via REST at startup and populated into the owner bot's cache so permission checks are fully cache-based with no per-call REST round-trips
- **Gateway latency metric** (`gdc.pool.gateway.latency`): round-trip latency for each speaker bot gateway connection exported as an OTel histogram
- **`gdc_bot_online` metric**: observable gauge emitted for each bot that is an active guild member; owner bot is always included, speaker bots only when registered in the guild — keeps cardinality bounded
- **Grafana dashboard**: initial dashboard for go-discord-caller covering pool bots, session speakers, guild metrics, and audio pipeline telemetry; dashboard file moved to `misc/dashboards/`

### Changed
- **Session metrics on voice state events**: active session speaker count is updated on `VOICE_STATE_UPDATE` in addition to session start/stop
- **`disgo` log level from config**: the disgo internal logger now honours `LOG_LEVEL` env var instead of always using the default level

### Fixed
- **`ViewChannel` permission not checked**: previous access check only verified `Connect + Speak`; denying "View Channel" in the Discord UI was silently ignored; all three permissions are now required

## [0.7.1] - 2026-04-22

### Added
- **Direct passthrough for `OneCaller` mode**: raw Opus bytes flow from the owner capture channel straight to all speaker outputs and the relay session — the entire mixer pipeline (decode, mix, encode) is skipped; zero CPU overhead for the single-caller case
- **Star topology direct output for `OneManyGuildCaller`**: owner Opus is forwarded raw to each speaker channel (no re-encode); decode happens only once for the relay mixer; per-speaker-channel mixers are eliminated
- **Guest direct output for `OneManyAllyCaller`**: guest `JoinSession` skips per-channel mixer creation and delivers relay audio directly to speaker outputs

### Changed
- **PCM buffer pool** (`GetPCM`/`PutPCM`): fanout goroutines and mixer tick now recycle `[]int16` PCM buffers via `sync.Pool`; superseded frames during drain and paused-mixer frames are returned immediately
- **Encoded frame pool** (`getEncodedFrame`/`PutEncodedFrame`): re-encoded Opus output buffers are recycled via `sync.Pool`; `VoiceProvider` returns each buffer before blocking for the next frame, eliminating ~50–200 allocations/sec across active mixers; pool capacity derived from `mixerBitrate` and `mixerFrameSize` (4× nominal CBR frame size)
- **Single-source passthrough copy removed**: `Mixer.tick` forwards `Frame.Opus` directly to the output channel instead of making a defensive copy — the fanout goroutine already produces an isolated copy per frame
- **Relay bridge consolidated**: `registerRelayInputs` now registers one shared Opus input channel and decodes each packet once, fanning the resulting `Frame` to all destination mixers; previously one decoder goroutine per destination channel
- **Relay bridge drain threshold** (`relayBridgeDrainThreshold = 3`): drain-to-latest only activates when > 3 packets are queued; previously always drained unconditionally
- **Buffer depths reduced**: `audioChanBuf` 50 → 10, `mixerOutputBuf` 50 → 10, `mixerInputDrainThreshold` 20 → 4, `providerDrainThreshold` 5 → 3 — all aligned to drain thresholds so latency caps at ~200 ms instead of accumulating silently
- **Provider drain preserves last frame**: `VoiceProvider` drain loop stops at `len(ch) > 1` (keeps one queued frame) instead of draining to empty, preventing mid-word audio cuts

## [0.7.0] - 2026-04-21

### Added
- **`mode:one-many` for `/start`**: new raid mode where the owner hears all speakers but speakers only hear the owner — useful for large raids where cross-talk between speaker channels is unwanted
- **Automatic audio pause on empty channels**: bots stop processing audio for a channel when no real users are listening, reducing idle CPU usage
- **Audio pipeline metrics**: mixer processing time and end-to-end audio latency are now exported as OTel metrics — `gdc.mixer.tick.duration` and `gdc.mixer.pipeline.latency`

### Changed
- **Lower audio latency**: stale audio frames are dropped when the pipeline falls behind, keeping audio close to real-time instead of playing back an accumulated delay
- **More reliable config persistence**: bot settings are now saved atomically, preventing corruption if the process is interrupted during a write

### Fixed
- **Spurious warnings on startup**: a harmless log warning that appeared on every clean boot has been removed

## [0.6.1] - 2026-04-20

### Added
- **`LOG_LEVEL` env var**: controls the minimum log level for both the stdout `slog` text handler and the OTel log bridge; accepted values: `debug`, `info`, `warn`, `error` (default: `info`); previously the level was hardcoded to `info` with no way to enable debug output at runtime
- **OTel log bridge level gating**: `telemetry.Setup` now wraps the `otelslog` handler in a `levelHandler` that short-circuits `Enabled()` at the configured level — prevents below-threshold records from being serialised and shipped via OTLP even when the bridge is active

### Fixed
- **Guest AllyCaller owner bot not capturing audio**: in `JoinSession` the owner bot was wired with `WithVoiceProvider` only — its capture channel was silently discarded and `EmptyVoiceReceiver` was used, so users speaking in the guest owner's channel were never relayed to the host; now `WithVoiceReceiver` is added and the capture channel is included as a source in `wireFanout`, mirroring the host `StartVoiceRaid` setup

### Changed
- **Mixer: decode once per source** (`wireFanout`): each incoming Opus packet is decoded to PCM exactly once in the fanout goroutine and the resulting `opus.Frame` (PCM + raw Opus bytes) is distributed to all downstream mixers; previously each mixer held its own `hraban.Decoder` and decoded independently — with 3 sources × 3 mixers this cuts decodes from 9 → 3 per 20 ms tick; decode scratch buffer moves from `Mixer` struct to each per-source goroutine (supersedes 0.6.0 pre-allocation in `NewMixer`)
- **Mixer: PLC removed**: 0.6.0 introduced a per-input silent-tick counter to skip Opus PLC after 25 ticks (~500 ms); with decoders gone from the mixer, PLC is eliminated entirely — a silent source simply contributes zero samples each tick
- **Mixer: single-source encode bypass**: when only one source is active the mixer forwards the original Opus packet directly, skipping the encode step entirely; the common single-speaker case now costs one `copy` instead of a full `Encode` call
- **Mixer: Timer-based tick** (was Ticker): `Run` now resets a `time.Timer` after each tick completes, preventing stale-frame back-pressure when a tick takes longer than 20 ms under load
- **Mixer: encoder tuned for voice relay**: bitrate set to 16 kbps (was ~32 kbps default), in-band FEC enabled, packet-loss percentage set to 5 % — smaller frames, built-in loss resilience; `SetVBR` omitted (not exposed by hraban/opus wrapper)
- **Mixer: 4× unrolled PCM accumulation loop**: inner accumulation loop unrolled to hint the compiler toward SIMD emission (SSE2/AVX2/NEON); `mixerPCMBuf` (1920) is always divisible by 4 so no tail loop is needed
- **Fanout read-only contract documented**: `wireFanout` carries an explicit comment that `Frame.Opus` is shared read-only across all targets; the mixer's single-source path copies it before forwarding downstream

## [0.6.0] - 2026-04-19

### Added
- **OpenTelemetry observability**: all three signals — traces, metrics, and logs — exported via OTLP gRPC to a single configurable endpoint; set `OTEL_ENDPOINT` (e.g. `alloy:4317`) to enable, leave empty to disable (no-op)
- **Distributed tracing**: `discord.command` span wraps every slash command execution with `command`, `guild.id`, and `user.id` attributes; `voice.session` and `voice.session.guest` spans track the full lifetime of host and guest voice raid sessions
- **Metrics**: `gdc.command.duration` (histogram), `gdc.command.total`, `gdc.voice.sessions.active`, `gdc.voice.session.start.total`, `gdc.voice.session.stop.total`
- **OTel log bridge**: when `OTEL_ENDPOINT` is set, the default `slog` logger is replaced with the `otelslog` bridge so all log lines are exported via OTLP and automatically carry `trace_id`/`span_id` when a context is provided
- **`onGuildMemberUpdate` event listener**: overwrites the member cache on every role change so `allowUser` picks up new role assignments on the very next audio frame without requiring a session restart

### Changed
- **Mixer CPU reduction (~60%)**: Opus encoder complexity lowered from 9 to 3; DTX enabled; PLC decodes skipped after 25 consecutive silent ticks (~500 ms) per input — avoids expensive PLC calls during sustained silence
- **Mixer allocations eliminated**: PCM accumulator, decode scratch buffer, and encode buffer are now pre-allocated once in `NewMixer` and reused on every tick via `clear()`; only the final encoded output slice is allocated per frame
- `bot.Run` now accepts a `context.Context`; the owner signal handler (`SIGINT`/`SIGTERM`) is set up in `main` via `signal.NotifyContext` and passed in — `bot.New` performs no network I/O
- All `slog` call sites updated to `slog.*Context` variants to carry trace context through to the log bridge

## [0.5.0] - 2026-04-16

### Added
- **`/start mode:` option**: `/start` now accepts an optional `mode` parameter with two choices:
  - `one` *(default)* — only the designated caller is captured; all speakers play back in listen-only mode
  - `many` — every bound speaker channel becomes a two-way participant; users in each channel hear the mixed audio of all other channels (mix-minus)
- **Multi-source voice mixing (mix-minus)**: When using `mode:many`, multiple users can speak simultaneously across different channels and all hear each other without echo — each channel only receives audio from *other* channels, never its own audio reflected back
- **Guild Caller mode (`/start mode:many`)**: Speaker bots in every bound channel both capture and play back audio, turning the whole speaker pool into a multi-channel conference relay
- **Guest listener mode by default**: A guest guild that joins with `/start code:XXXXXX` (no `mode` option) is in **listener-only** mode — it receives all host audio but its own users are not captured; add `mode:many` to enable capture on the guest side (only effective when the host also uses `mode:many`)
- **Relay mixer for inter-guild audio**: All audio sources are continuously mixed into a single relay stream broadcast to guest guilds, so guests hear the full conversation regardless of how many callers are active on the host
- **Voice Flow documentation**: New [VOICE_FLOW.md](docs/VOICE_FLOW.md) with detailed signal flow diagrams for each raid mode


## [0.4.1] - 2026-04-10

### Fixed
- **`allowUser` blocking on audio frames**: replaced per-frame REST `GetMember` fallback with a non-blocking approach — a single `RequestMembers` gateway op at session start pre-fetches all users currently in the owner's voice channel; `onVoiceJoin` overwrites the cache with the full member (including `RoleIDs`) from the event, preventing stale partial entries written by `VOICE_STATE_UPDATE`

### Changed
- `internal/discache` package removed — disgo's built-in `cache.NewCache` / `cache.NewGroupedCache` are identical implementations; `cache.WithMemberCache`, `cache.WithRoleCache`, and `cache.WithGuildCache` removed from bot wiring since disgo creates them automatically when only `cache.WithCaches(cache.FlagsAll)` is set
- Audio frame channel buffer size extracted to `audioChanBuf` constant in `manager/service.go`

## [0.4.0] - 2026-04-09

### Added
- **Inter-guild relay (`/start code:XXXXXXXX`)**: a guild can join another guild's active voice raid as a guest — the owner bot relays audio from the host and all enabled speakers join their bound channels; the session tears down automatically when the host stops or the guest cancels
- **Persistent relay codes**: each guild is assigned a unique 8-character base32 relay code stored in YAML; codes are generated on first guild seed (startup or bot join) and guaranteed collision-free across all guilds; visible in `/status`
- **Guest owner relay**: when a guest guild joins a session, its owner bot also connects to its bound channel as a voice relay (not just the speaker bots), enabling full fan-out on the guest side
- **Guest guild names in host `/status`**: the host's Voice Raid line now lists the names of all connected guest guilds, e.g. `🔴 active (3 speakers joined) — guests: GuestServer1, GuestServer2`
- **`/status` guild and host names**: guild display name shown at the top of every status message; guest sessions show the host guild name next to the relay code
- **Speaker bind menu — range navigation buttons**: Prev/Next replaced with labeled page-range jump buttons (`1-3`, `4-6`, …); the current page is highlighted (primary, disabled); a sliding window of 4 keeps the row within Discord's 5-button limit for large pools
- **`internal/discache` package**: `FlatCache[T]` and `GroupedCache[T]` extracted from the `bot` package into a reusable `internal/discache` package; both implement the corresponding `disgo/cache` interfaces with compile-time assertions
- **Guild cache wired**: owner bot now uses a custom `FlatCache[discord.Guild]` via `cache.WithGuildCache`, enabling guild name lookups from `ownerClient.Caches.Guild()`

### Changed
- `StartVoiceRaid` now returns `(relay.RelayCode, error)` instead of `error`; the relay code is derived from the persistent per-guild store value
- `JoinChannel` signature changed to `(ctx, guildID, userID)` — bound channel lookup moved inside the method; callers no longer need to look up the channel ID themselves
- `SeedGuild` is now called on `GUILD_CREATE` events (bot joining a new server) to seed speakers and ensure a relay code is generated immediately
- `relay.RelayCode` introduced as a named type alias for `string` used throughout the API
- `groupedCache` TTL (`cacheEntity` wrapper) removed — the 5-minute eviction was silently causing `Caches.Member()` to return `false`, blocking callers from speaking after the TTL expired

## [0.3.0] - 2026-04-03

### Added
- **Setup UI — "Bind Roles" page**: capture role and manager role selectors extracted from the main setup menu into a dedicated sub-page, navigated via a `🎭 Bind Roles` button alongside `⚙️ Bind Speakers`
- **Setup UI — "Add Speaker" sub-page**: `➕ Add Speaker` moved to the main menu and now updates the message in-place showing the OAuth invite link and a `🏠 Main Menu` return button, keeping navigation consistent
- **Speaker gateway watchdog**: `pool.Service.StartWatchdog` runs every 30 s; logs a warning for any disconnected gateway (disgo's internal backoff handles reconnection) and actively reconnects bots whose gateway never connected at startup
- **Gateway reconnection on member join**: `TrySeedMember` and `SeedExistingSpeakers` attempt `pool.Reconnect` before giving up when `newSpeaker` fails due to a missing pool client
- **Recovery for unregistered guild members**: `NextSpeakerID` now calls `TrySeedMember` in the background for any pool bot that is already a guild member but missing from the speakers map (e.g. seeding failed at startup)
- **Caller role check on voice join**: `onVoiceJoin` logs whether the joining user holds the configured capture role (`allowedToSpeak`)
- **Hard startup validation**: `bot.New` returns an error if any speaker gateway fails to connect; owner gateway failure in `bot.Run` is surfaced as an error to `main`

### Changed
- `pool.ConnectPool` stores a `*bot.Client` for every valid-token bot even when `OpenGateway` fails, preserving the token for later reconnection
- `GetClientByID` now returns `false` for bots whose gateway is not in `StatusReady` (was: any stored client)

## [0.2.0] - 2026-03-28

### Added
- Owner bot invite URL is now logged at startup automatically
- Architecture diagram (Mermaid) added to README and discord app setup docs

### Breaking Changes
- Speaker token env var renamed from `DISCORD_SPEAKER_N_BOT_TOKEN` to `DISCORD_SPEAKER_BOT_TOKEN_N`; all env vars are now scanned via regex so gaps in numbering are fully supported

### Other changes
- Guild IDs for slash command sync are now sourced from the `Ready` event instead of polling the cache; falls back to global registration after a 10s timeout
- Background cleanup goroutine in `groupedCache` with a `Stop()` method for graceful shutdown
- `strconv.Atoi` errors in `handleSpeakersPage`, `handleToggleSpeaker`, and `handleBindChannel` are now logged instead of silently ignored
- `ownerClient.Caches.SelfUser()` return value checked in all call sites inside `manager.Service` — prevents a nil ID being used when the cache is not yet populated

## [0.1.0] - 2025-03-25

### Added

#### 🔊 Voice Relay Engine
- Owner bot listens in designated voice channel, capturing audio from members with configured capture role
- Speaker bots (unlimited) join bound voice channels and playback relayed audio in real time
- End-to-end encrypted audio via Discord's DAVE E2EE protocol through disgo and godave/libdave

#### 🤖 Speaker Pool
- Speaker bots loaded from sequential `DISCORD_SPEAKER_BOT_TOKEN_N` environment variables at startup
- All speaker gateways pre-connect concurrently for minimal join latency
- Speakers automatically registered on guild join, removed on guild leave

#### ⚙️ Interactive Setup UI
- `/setup` — paginated slash-command with Discord component menus for capture role, manager role, owner channel, and speaker binding
- `/bind-role` — directly set capture role
- `/bind-manager-role` — directly set manager role

#### 🚀 Voice Raid Management
- `/start` — caller bot joins channel; enabled speakers join theirs; relay begins
- `/stop` — speakers leave; relay stops; session torn down cleanly
- `/status` — ephemeral summary of bindings and session state

#### 🔐 Role-Based Access Control
- Administrator permission or manager role required for `/setup`, `/bind-role`, `/bind-manager-role`
- Manage Server permission or manager role required for `/start` and `/stop`

#### 💾 Persistent State
- All per-guild bindings persisted to YAML file (`store.yaml` by default)
- Thread-safe read/write; configurable via `STORE_PATH` environment variable

#### 🐳 Docker Support
- Multi-stage Dockerfile installs libdave, compiles with CGO
- CI pipeline builds on every push/PR; tagged images pushed to Docker Hub on version tags
