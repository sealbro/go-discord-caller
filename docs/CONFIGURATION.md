# Configuration

Every setting is an environment variable. A `.env` file in the working
directory is read too (via [godotenv](https://github.com/joho/godotenv)), and
[`.env.example`](../.env.example) lists them all, commented out. Only the
Discord bot tokens are needed to run. Everything else has a default.

## Discord bots

| Variable | Required | Description |
|---|---|---|
| `DISCORD_OWNER_BOT_TOKEN` | ✅ | Token for the owner bot: it runs the slash commands and captures the callers |
| `DISCORD_SPEAKER_BOT_TOKEN_1`, `_2`, … `_N` | ⚠️ | Tokens for the speaker bots, one per squad channel. Any numeric suffix works and gaps in the numbering are fine. At least one is needed for voice relay |

See [Discord app setup](../README.md#discord-app-setup) for creating the bots.

## Storage

| Variable | Default | Description |
|---|---|---|
| `STORE_PATH` | `store.yaml` | Path of the file that keeps each server's setup (roles, speaker channels, relay codes) |
| `STORE_ENCRYPTION_KEY` | unset | Encrypts that file at rest (AES-256-GCM): base64 of 32 bytes, e.g. `openssl rand -base64 32`. A plain file is rewritten encrypted. Keep the key: the file cannot be read without it |

## Sessions

| Variable | Default | Description |
|---|---|---|
| `SESSION_IDLE_TIMEOUT` | `10m` | How long a voice raid may stay [idle](VOICE_FLOW.md#when-a-raid-ends) before it stops: no caller speaking with someone to hear them. A caller muted in Discord or with **Mute me** in `/status` counts as silent, except while the raid is shared with an ally. `0` disables it |
| `ABOUT_URL` | unset | The bot's own page, e.g. `https://gocaller.bot/`. The Guide buttons in `/setup`, the setup wizard and refusals, and the About button on the `/status` of a member without the capture role link to it. Unset hides them |

## Mixed audio

With one caller the bot forwards the caller's own audio unchanged, and none of
these settings apply. With two or more callers, or across servers, the bot
decodes, mixes and re-encodes the audio. These settings shape that encode.
They apply to raids started after the bot starts.

| Variable | Default | Description |
|---|---|---|
| `MIXER_MAX_BITRATE` | `64000` | Highest bitrate of mixed audio, `8000` to `510000` bit/s. Each mix follows its voice channel's bitrate up to this |
| `MIXER_CHANNELS` | `stereo` | Mixed audio as `mono` or `stereo` |
| `MIXER_COMPLEXITY` | `8` | Opus encoder complexity, `0` to `10`. Lower costs less CPU |
| `MIXER_FEC` | `on` | Loss protection (in-band FEC): `on` or `off` |

Which values to pick, from the scored audio tests (`make test-quality`, see
[CONTRIBUTING](../CONTRIBUTING.md#tests)):

- **Bitrate:** 64 kbps is the knee. Higher bitrates score no better for mixed
  voice, so raise `MIXER_MAX_BITRATE` only for boosted channels if at all.
- **Channels:** callers' voices are mono, so `mono` sounds the same as `stereo`
  at 64 kbps and up and mixes with about a third less CPU. At 32 kbps, `mono`
  is clearly better.
- **Complexity:** `5` or `4` sounds about the same as `8` with about 45% less
  encoding CPU, and `7` about 25% less. `2` and `0` save up to 75%, but audio
  relayed to another server and mixed again there loses a little clarity.
  Encoding is the largest CPU cost while several callers talk at once, so this
  is the setting to lower on a small host.
- **Loss protection:** with `on`, a listener rebuilds a lost packet from the
  next one, which keeps words intact at a few percent packet loss. `off` sounds
  very slightly cleaner on a perfect network and costs about two thirds less
  encoding CPU, but lost packets become gaps. Keep it `on` unless CPU is the
  limit. Loss protection stays on at every complexity: below `7` the bot keeps
  the encoder in the mode that carries it.

## Telemetry

| Variable | Default | Description |
|---|---|---|
| `OTEL_ENDPOINT` | unset | OTLP gRPC endpoint for traces, metrics and logs, e.g. `alloy:4317`. Unset disables telemetry |
| `OTEL_METRIC_EXPORT_INTERVAL` | `60000` | How often metrics are sent, in milliseconds |
| `METRICS_COUNTER_TAIL` | `5m` | How long per-server and per-bot metrics keep being sent after they change, see [Quiet series](METRICS.md#quiet-series) |
| `PYROSCOPE_ENDPOINT` | unset | Pyroscope push URL for continuous profiling, e.g. `http://alloy:4040`. Unset disables it |

The metrics are listed in [METRICS.md](METRICS.md).

## Logging

| Variable | Default | Description |
|---|---|---|
| `LOG_LEVEL` | `info` | Minimum log level: `debug`, `info`, `warn` or `error` |
| `VOICE_LOG_LEVEL` | `off` | Log level of disgo's voice layer: `debug`, `info`, `warn`, `error` or `off`. `warn` helps debug audio |

An invalid value in any of these settings is logged as a warning at startup and
the default is used. The startup log line `mixer settings` shows the mixed
audio settings in effect.

## Tests only

| Variable | Description |
|---|---|
| `TEST_ALLOW_BOTS` | `true` lets bot accounts with the caller role be captured and skips the channel-access check. Used by the integration tests. Never set it in production |

The integration tests read their own `E2E_*` variables, see
[INTEGRATION_TESTS_SETUP.md](INTEGRATION_TESTS_SETUP.md).
