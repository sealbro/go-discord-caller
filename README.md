# go-discord-caller

A Go Discord bot that captures voice audio and relays it live to every bound speaker bot — across one or multiple Discord servers simultaneously. Supports single-caller broadcast and full multi-channel conference modes with mix-minus audio mixing. Premium voice quality for free, in every caller mode.

If this project is useful to you, please consider giving it a ⭐ on GitHub — it helps others discover the project and motivates continued development.

[![GitHub stars](https://img.shields.io/github/stars/sealbro/go-discord-caller?style=social)](https://github.com/sealbro/go-discord-caller)
[![GitHub release](https://badgen.net/github/release/sealbro/go-discord-caller?icon=github&label=go-discord-caller)](https://github.com/sealbro/go-discord-caller/)
[![Docker pulls](https://badgen.net/docker/pulls/sealbro/go-discord-caller?icon=docker&label=go-discord-caller)](https://hub.docker.com/r/sealbro/go-discord-caller/)
[![Try the bot](https://img.shields.io/badge/Try%20the%20bot-Invite%20to%20Discord-5865F2?logo=discord&logoColor=white)](https://discord.com/oauth2/authorize?client_id=1484911601210495038&scope=bot&permissions=281475021800704)
[![Discord Bots](https://top.gg/api/widget/servers/1484911601210495038.svg)](https://top.gg/bot/1484911601210495038)

## Try it out

Don't want to host anything? Click the **Try the bot** badge above to invite the hosted owner bot to your server, then follow [Discord app setup → step 2](#2-finish-the-bot-setup) to bind roles and add speaker bots via `/setup`.

> The hosted bot is ready to use — invite it and run `/setup`. It is free and runs at
> the maintainer's expense, so it has a limited number of speakers. Want unlimited
> speakers or full control? Self-host it with your own owner + speaker bot tokens.

## How it works

[Voice Flow](docs/VOICE_FLOW.md) – detailed signal flow and component interaction diagrams

```mermaid
---
config:
  look: classic
  layout: dagre
---
graph TB
    subgraph Discord Guild
        CR["🎙️ Capture Role - 'caller'"]
        subgraph Owner Bot
            OB["🤖 Owner / Caller Bot"]
            OCH["🔊 Owner Voice Channel"]
        end

        subgraph Speaker Bots
            SP1["📢 Speaker Bot 1"]
            SP2["📢 Speaker Bot 2"]
            SP3["📢 Speaker Bot N"]
            SCH1["🔉 Speaker Channel 1"]
            SCH2["🔉 Speaker Channel 2"]
            SCH3["🔉 Speaker Channel N"]
        end

    end

    CR -- "🗣️ user with role speaks" --> OCH
    OB -- "👂 listens & captures audio" --> OCH
    OB -- "📡 relays audio frames" --> SP1
    OB -- "📡 relays audio frames" --> SP2
    OB -- "📡 relays audio frames" --> SP3
    SP1 -- "▶️ plays back" --> SCH1
    SP2 -- "▶️ plays back" --> SCH2
    SP3 -- "▶️ plays back" --> SCH3
```

The diagram above shows the default **One shot caller** mode. The system uses **two types of Discord bots**:

| Role                   | Description                                                                                                                                                                                                             |
|------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| **Owner / Caller bot** | The main bot. It listens in a voice channel, captures audio from members with the configured capture role (never from bots), and fans it out to all speaker bots.                                                                           |
| **Speaker bots**       | A pool of secondary bots. In default mode each speaker joins its bound channel and plays back relayed audio. In **Squad callers** mode (`/start mode:many`) speakers also capture audio, enabling full conference relay. |

All speaker gateways are pre-connected at startup. When a voice raid is started, the owner bot joins its channel, every enabled speaker joins theirs, and audio is streamed in real time via [disgo](https://github.com/disgoorg/disgo) + [godave / libdave](https://github.com/disgoorg/godave) (Discord's DAVE E2EE audio protocol).

### Caller modes

Who hears who depends on the mode (🟢 solid = can hear, 🔇 red dashed = cannot hear).

```mermaid
---
config:
  look: classic
  layout: dagre
---
flowchart TB
    subgraph M1["1️⃣ One shot caller — /start mode:one"]
        direction LR
        O1["🎙️ Owner"] -->|"🟢 hears"| A1["🔊 Speaker 1"]
        O1 -->|"🟢 hears"| B1["🔊 Speaker 2"]
        A1 -.->|"🔇 can't"| O1
        B1 -.->|"🔇 can't"| O1
        A1 -.->|"🔇 can't"| B1
    end

    subgraph M2["2️⃣ Squad callers — /start mode:many"]
        direction LR
        O2["🎙️ Owner"] <-->|"🟢"| A2["🔊 Speaker 1"]
        O2 <-->|"🟢"| B2["🔊 Speaker 2"]
        A2 <-->|"🟢"| B2
    end

    subgraph M3["3️⃣ Lead and squads — /start mode:one_many"]
        direction LR
        O3["🎙️ Owner ⭐ hub"] -->|"🟢 owner → all"| A3["🔊 Speaker 1"]
        O3 -->|"🟢 owner → all"| B3["🔊 Speaker 2"]
        A3 -->|"🟢 → owner"| O3
        B3 -->|"🟢 → owner"| O3
        A3 -.->|"🔇 can't"| B3
        B3 -.->|"🔇 can't"| A3
    end

    M1 ~~~ M2
    M2 ~~~ M3

    linkStyle 0,1,5,6,7,8,9,10,11 stroke:#22c55e,stroke-width:3px
    linkStyle 2,3,4,12,13 stroke:#ef4444,stroke-width:1.5px,stroke-dasharray:4
```

- **1️⃣ One shot caller**, the default: the owner talks, speakers only listen and can't talk back.
- **2️⃣ Squad callers**: full conference, everyone hears everyone (mix-minus echo prevention).
- **3️⃣ Lead and squads**: the owner is the hub. It hears all speakers, but each speaker only hears the owner, not each other.

Each server picks its default mode in `/setup`, and `/start mode:` picks another one for a single raid.

## Features

- **Multi-speaker relay** – unlimited speaker bots, each bound to a different voice channel
- **Three caller modes** 
  - **One shot caller** (`mode:one`), the default until a server picks another in `/setup`: a broadcast where only the owner's channel is captured,
  - **Lead and squads** (`mode:one_many`): hub-and-spoke, where speakers only hear the owner,
  - **Squad callers** (`mode:many`): a full multi-channel conference where every bound channel captures and plays back audio with mix-minus echo prevention
- **Automatic audio pause** – bots stop processing audio for channels with no active listeners, reducing idle resource usage
- **Idle auto-stop** – a raid where no caller speaks, or no one in a speaker's channel hears them, stops by itself after `SESSION_IDLE_TIMEOUT` (see [When a raid ends](docs/VOICE_FLOW.md#when-a-raid-ends))
- **Inter-guild relay** – guest guilds join a host session via relay code; guests are listener-only by default, or active participants with **Squad callers** (`mode:many`)
- **Persistent relay codes** – each guild has a unique 8-character code stored in YAML; shared via `/status` so other servers can join
- **Per-guild configuration** – capture role, manager role, owner channel, and per-speaker bindings are stored per guild and survive restarts
- **Interactive setup UI** – paginated slash-command menus with dropdowns, toggle buttons, and quick page-range navigation; no manual config file needed
- **Role-based access control** – a dedicated manager role controls who can start/stop raids without granting full admin
- **Auto-seeding** – speaker bots already in a guild are automatically registered on startup or when they join later
- **Speaker gateway watchdog** – every 30 s reconnects any speaker gateway that failed at startup and logs a warning for any that is not connected
- **Localization** – slash-command descriptions and the setup UI are translated into 15 languages (English, Español, Deutsch, Français, Italiano, Português, Polski, Русский, Українська, Türkçe, Tiếng Việt, 日本語, 한국어, 简体中文, 繁體中文); the language is auto-detected from each user's Discord client locale and can be pinned per guild from `/setup`. Translations are machine-made: if something reads wrong in your language, [report it](https://github.com/sealbro/go-discord-caller/issues/new?template=translation_fix.yml)

## Slash commands

> The manager role is configured inside `/setup`. "Manager" below means the Manage Server permission or the manager role. Anyone may run `/status`, and only managers see the relay code. The `mode` option is picked from a list: `one` appears as "One shot caller", `many` as "Squad callers" and `one_many` as "Lead and squads".

| Command                        | Required role | Description                                                                                                                                       |
|--------------------------------|---------------|---------------------------------------------------------------------------------------------------------------------------------------------------|
| `/setup`                       | Administrator | Open the interactive setup panel (capture role, manager role, owner-channel picker, default `/start` mode, speaker binder, language, priority mode default)               |
| `/start`                       | Manager       | Start a voice raid in the server's default mode, picked in `/setup` (**One shot caller** until one is picked) |
| `/start mode:one`              | Manager       | Start a voice raid in **One shot caller** mode — only the designated caller is captured; speakers play back in listen-only                             |
| `/start mode:one_many`         | Manager       | Start a voice raid in **Lead and squads** mode — the owner hears all speakers, but speakers only hear the owner; prevents cross-talk in large raids |
| `/start mode:many`             | Manager       | Start a voice raid in **Squad callers** mode — every bound channel captures and plays back audio with mix-minus echo prevention                    |
| `/start code:XXXXXX`           | Manager       | Join an existing relay session as a **listener** — receives host audio but does not capture locally                                               |
| `/start code:XXXXXX mode:many` | Manager       | Join an existing relay session as an **active participant** — also captures local audio (only effective when the host uses `mode:many` or `mode:one_many`) |
| `/start code:XXXXXX mode:one_many` | Manager   | Join an existing relay session as a **hub-and-spoke participant** — members in your speaker channels are heard by the host owner, and every local channel hears the host owner (only effective when the host uses `mode:many` or `mode:one_many`) |
| `/stop`                        | Manager       | Stop the active voice raid and make all speakers leave their channels                                                                             |
| `/status`                      | Anyone | Managers see the capture role, manager role, owner channel, speaker bindings, relay code and session state; everyone else sees in plain words whether a raid runs, and a member without the capture role is told what the bot does and whom to ask for the role. During a raid a caller sees whether they are heard right now, with a **Mute me** button that stops relaying them until they unmute or the raid ends. Managers switch [priority mode](#priority-mode-setup) on or off here (the server default is set in `/setup`) and list the raid's callers, active and muted |

### Priority mode setup

Priority mode relays a caller only while they speak with Discord's priority speaking on, so callers set it up once before their first priority raid ([Discord's guide](https://support.discord.com/hc/en-us/articles/360011876531-Setting-up-Priority-Speaker)):

1. **Server admin:** Server Settings → Roles → the capture role → turn on **Priority Speaker**. `/start` and `/status` warn, naming the role, when it is missing.
2. **Each caller** binds a priority key under User Settings → Keybinds → **Add a Keybind**, matching their Input Mode (User Settings → Voice & Video):

   | Input Mode | Keybind action | Giving a call |
   |---|---|---|
   | **Voice Activity (recommended)** | **Voice Activity Priority** | press the key, then speak |
   | Push to Talk | **Push to Talk (Priority)** | hold the key while speaking |

Priority keybinds exist only in Discord's desktop app, so callers on a phone are not relayed while priority mode is on.

**When to turn it on:** while priority mode is off, the `/start` reply and a manager's `/status` suggest it once the raid has two callers or more for each of its bots, the owner bot included: 8 callers for 4 bots. The suggestion repeats the setup above and comes with a button to turn priority on. It stops once a manager switches priority mode during the raid, either way.

## Inter-guild relay

Each guild has a persistent **relay code** (8-character, e.g. `A3BX7KQP`) shown in `/status`. Administrators can reset it from `/setup` (not during a raid).

**To start a cross-guild relay:**

1. Guild A runs `/start` (or `/start mode:many`) — its session becomes active; the relay code is visible in `/status`.
2. Guild B runs `/start code:A3BX7KQP` — its speakers connect in **listener-only** mode and receive all audio from Guild A.
3. To have Guild B's users also heard in Guild A, Guild A must use `mode:many` (or `mode:one_many`) and Guild B must join with `/start code:A3BX7KQP mode:many` (or `mode:one_many`). If the host does not allow it, a guest asking for more is downgraded to a listener.
4. When Guild A runs `/stop`, all guest sessions are torn down automatically.

## Configuration

Configuration is loaded from environment variables (a `.env` file in the working directory is also supported via [godotenv](https://github.com/joho/godotenv)).

| Variable                      | Required | Description                                                                                             |
|-------------------------------|----------|---------------------------------------------------------------------------------------------------------|
| `DISCORD_OWNER_BOT_TOKEN`     | ✅        | Token for the owner / caller bot                                                                        |
| `DISCORD_SPEAKER_BOT_TOKEN_1` | ⚠️       | Token for the first speaker bot                                                                         |
| `DISCORD_SPEAKER_BOT_TOKEN_2` | ⚠️       | Token for the second speaker bot                                                                        |
| `DISCORD_SPEAKER_BOT_TOKEN_N` | ⚠️       | … any numeric suffix; gaps in numbering are supported                                                   |
| `SESSION_IDLE_TIMEOUT`        | ❌        | How long a voice raid may stay [idle](docs/VOICE_FLOW.md#when-a-raid-ends) before it stops (default: `10m`; `0` disables) |
| `METRICS_COUNTER_TAIL`        | ❌        | How long per-server and per-bot metrics keep being sent after they change, see [Quiet series](docs/METRICS.md#quiet-series) (default: `5m`) |
| `MIXER_MAX_BITRATE`           | ❌        | Highest bitrate for mixed audio, which follows the voice channel's bitrate up to it: `8000`–`510000` bit/s (default: `64000`) |
| `MIXER_CHANNELS`              | ❌        | Mixed audio as `mono` or `stereo` (default: `stereo`). Voices are mono, so `mono` sounds the same and mixes with about a third less CPU |
| `MIXER_COMPLEXITY`            | ❌        | Opus encoder complexity for mixed audio, `0`–`10` (default: `8`). `5` sounds about the same with about 45% less encoding CPU; lower values save little more |
| `MIXER_FEC`                   | ❌        | Loss protection in mixed audio, `on` or `off` (default: `on`). `off` sounds slightly cleaner on a perfect network and costs about two thirds less encoding CPU, but listeners hear lost packets as gaps |
| `ABOUT_URL`                   | ❌        | The bot's own page, e.g. `https://gocaller.bot/`: the Guide buttons in `/setup`, the setup wizard and refusals, and the About button on the `/status` of a member without the capture role, link to it; empty or unset hides them |
| `STORE_PATH`                  | ❌        | Path to the YAML persistence file (default: `store.yaml`)                                               |
| `STORE_ENCRYPTION_KEY`        | ❌        | Encrypts the store file at rest (AES-256-GCM): base64 of 32 bytes, e.g. `openssl rand -base64 32`. A plain file is rewritten encrypted. Keep the key: the file cannot be read without it |
| `OTEL_ENDPOINT`               | ❌        | OTLP gRPC endpoint for traces, metrics, and logs (e.g. `alloy:4317`); empty or unset disables telemetry |
| `OTEL_METRIC_EXPORT_INTERVAL` | ❌        | How often metrics are sent, in milliseconds (default: `60000`) |
| `PYROSCOPE_ENDPOINT`          | ❌        | Pyroscope push URL for continuous profiling (e.g. `http://alloy:4040`); empty or unset disables it      |
| `LOG_LEVEL`                   | ❌        | Minimum log level: `debug`, `info`, `warn`, `error` (default: `info`)                                   |
| `VOICE_LOG_LEVEL`             | ❌        | Log level for disgo's voice layer: `debug`, `info`, `warn`, `error` or `off` (default: `off`; `warn` helps debug audio) |

> At least one speaker token is strongly recommended; without any, voice relay will not work.

## Discord app setup

### 1. Create the bots and start the service

For each bot (owner first, then one per speaker) go to [https://discord.com/developers/applications](https://discord.com/developers/applications), click **New Application**, give it a name, set a profile image and banner.

Then open the **Bot** section:
- Click **Reset Token**, copy and save it — you won't see it again
- **Owner bot only:** enable **Server Members Intent** under *Privileged Gateway Intents* (once the bot reaches 10,000 users, Discord asks you to apply for it)

Add all tokens to your `.env`:

```env
DISCORD_OWNER_BOT_TOKEN=your-owner-token
DISCORD_SPEAKER_BOT_TOKEN_1=your-speaker-1-token
DISCORD_SPEAKER_BOT_TOKEN_2=your-speaker-2-token
```

Start the service (see [Running locally](#running-locally) or [Docker](#docker)).

To invite the **owner bot** to your server, open the **Installation** section, copy the Install Link and append the required scope and permissions:

```
https://discord.com/oauth2/authorize?client_id=<client_id>&scope=bot&permissions=281475021800704
```

> The ready-to-use invite URL is also printed to the logs automatically when the bot starts (`owner bot invite URL`).

> See [Bot permissions](docs/PERMISSIONS.md) for what each permission is used for.

> Speaker bots do **not** need to be added to the server manually — use the `/setup` command after the bot is running to invite them one by one.

### 2. Finish the bot setup

1. In your Discord server, run `/setup` to open the interactive panel:
   - Bind the **capture role** (required) — only members with this role have their voice relayed, and bots never are, even with the role; `/start` refuses until it is set. A server joining with a relay code needs its own capture role too, unless it only listens
   - Bind the **manager role** — members with this role can use `/start` and `/stop`
   - Bind the **owner bot** to a voice channel
   - Add speaker bots via the **Add Speaker** button and bind each to a voice channel — every bot needs its own channel, `/setup` refuses one that another bot already uses
   - Optionally pin a **language** for the server (otherwise each user sees their own Discord client language)
2. Run `/start` to begin a voice raid.
3. Share your relay code (from `/status`) with another server so they can join with `/start code:XXXXXX`.

---

## Running locally

```bash
go run ./cmd/bot
```

> **Dependencies:** the bot links against [libdave](https://github.com/disgoorg/godave) (CGO). Make sure `libdave` is installed and `PKG_CONFIG_PATH` points to its `.pc` file. See the Dockerfile for a reference install script.

## Docker

### Pull from Docker Hub

```bash
# Pull and run (recommended)
docker run -d \
  --env-file .env \
  -e STORE_PATH=/data/store.yaml \
  -v $(pwd)/data:/data \
  sealbro/go-discord-caller
```

The YAML store is mounted from `./data/store.yaml` on the host so bindings survive container restarts.

Individual env variables can be passed with `-e` instead of `--env-file`:

```bash
docker run -d \
  -e DISCORD_OWNER_BOT_TOKEN=your-owner-token \
  -e DISCORD_SPEAKER_BOT_TOKEN_1=your-speaker-1-token \
  -e STORE_PATH=/data/store.yaml \
  -v $(pwd)/data:/data \
  sealbro/go-discord-caller
```

### Build locally

```bash
docker build -t go-discord-caller .

docker run -d --env-file .env go-discord-caller
```

The multi-stage build installs `libdave`, compiles the binary with CGO, then copies the binary and all shared-library dependencies into a minimal `distroless/base` image.

## Articles

- [Building a Discord Caller (Voice Relay) Bot in Go](https://dev.to/sealbro/building-a-discord-caller-voice-relay-bot-in-go-5b9h)

## Changelog

See [CHANGELOG.md](CHANGELOG.md) for the full release history.

## Contributing

Bug reports, translations and patches are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).
Start there before building locally: the project needs CGO and `libdave`, so Docker is the easier dev path.

Questions and ideas belong in [Discussions](https://github.com/sealbro/go-discord-caller/discussions);
bugs go through the [issue templates](https://github.com/sealbro/go-discord-caller/issues/new/choose).

## Security

Found a vulnerability? Report it privately — see [SECURITY.md](SECURITY.md). Please don't open a public issue for it.

## License

Since version 0.13.0, go-discord-caller is licensed under the [Elastic License 2.0](LICENSE):
you may use, modify and self-host it for free, but you may not provide it to others as a
hosted or managed service. Versions 0.12.3 and earlier remain available under Apache-2.0.

Running your own instance for your own community — your server, your guild, or an
alliance of guilds you play with — is allowed. What needs a commercial licence is
offering it as a service to the public or to customers. For a commercial licence,
[ask the maintainer](https://github.com/sealbro/go-discord-caller/discussions).
