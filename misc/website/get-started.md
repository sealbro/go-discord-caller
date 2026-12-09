---
title: "Get Started: Self-Host the Discord Shot Caller & Voice Relay Bot"
description: >-
  Self-hosted Discord shot caller and voice relay bot in Go. One shotcaller
  speaks and their audio is broadcast live to multiple speaker bots across one or
  many Discord servers, with mix-minus mixing and DAVE end-to-end encryption.
  Free to self-host.
---

# Get started: self-host the shot caller bot

**go-discord-caller** captures your **shot caller's** voice and **broadcasts it live to multiple speaker bots — across one or many Discord servers at once**. It supports single-caller broadcast, hub-and-spoke, and full multi-channel conference modes with mix-minus audio mixing and Discord's DAVE end-to-end encryption.

[:simple-discord: Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038){ .md-button .md-button--primary }
[:material-github: View on GitHub](https://github.com/sealbro/go-discord-caller){ .md-button }

*The hosted bot is free to use and has 10 speaker bots (more on request), see the [terms](terms.md). Self-hosting is free under the Elastic License 2.0, with unlimited speakers and servers.*

## Why use it

[Free vs paid shot-caller bots →](free-shot-caller-bot.md){ .md-button }

- **Free to self-host (Elastic License 2.0)** — no monthly fee, no trial wall.
- **Unlimited servers & speakers when self-hosted** — inter-guild relay across any number of Discord servers; one speaker bot per voice channel, as many as you want. The hosted bot has 10 speaker bots, and more can be added on request.
- **Three caller modes** — one-caller broadcast, hub-and-spoke, or full conference with mix-minus echo prevention.
- **End-to-end encrypted audio** — uses Discord's DAVE E2EE voice protocol via [godave / libdave](https://github.com/disgoorg/godave).
- **Self-hosted & private** — runs in Docker; bindings persist in a YAML store you control.
- **Localized** — slash commands and setup UI in 15 languages (English, Español, Deutsch, Français, Italiano, Português, Polski, Русский, Українська, Türkçe, Tiếng Việt, 日本語, 한국어, 简体中文, 繁體中文).

## How it works

One **owner / caller bot** listens in a voice channel and captures audio from users with a configured role, then fans it out to a pool of **speaker bots**, each playing back in its own channel — in the same server or in allied servers via a relay code.

![A raid in progress: the owner bot in the main channel and one speaker bot in each party channel](assets/screenshots/01-raid-voice-channels.png){ width="300" loading=lazy }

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

See the [detailed voice flow](voice-flow.md) and [end-to-end latency breakdown](latency.md).

## Caller modes

Who hears who depends on the mode (🟢 solid = can hear, 🔇 red dashed = cannot hear).

```mermaid
---
config:
  look: classic
  layout: dagre
---
flowchart TB
    subgraph M1["1️⃣ One caller — /start mode:one"]
        direction LR
        O1["🎙️ Owner"] -->|"🟢 hears"| A1["🔊 Speaker 1"]
        O1 -->|"🟢 hears"| B1["🔊 Speaker 2"]
        A1 -.->|"🔇 can't"| O1
        B1 -.->|"🔇 can't"| O1
        A1 -.->|"🔇 can't"| B1
    end

    subgraph M2["2️⃣ Many callers — /start mode:many"]
        direction LR
        O2["🎙️ Owner"] <-->|"🟢"| A2["🔊 Speaker 1"]
        O2 <-->|"🟢"| B2["🔊 Speaker 2"]
        A2 <-->|"🟢"| B2
    end

    subgraph M3["3️⃣ One ↔ many / star — /start mode:one_many"]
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

- **1️⃣ One caller** — the owner talks, speakers only listen and can't talk back.
- **2️⃣ Many callers** — full conference: everyone hears everyone (mix-minus echo prevention).
- **3️⃣ One ↔ many / star** — the owner is the hub: it hears all speakers, but each speaker only hears the owner, not each other.

The same in one table. A *caller* is a member with the capture role; everyone else is never relayed.

| Mode | Caller in the owner's channel | Caller in a speaker's channel |
|---|---|---|
| 1️⃣ One caller (`mode:one`) | heard in every channel | not relayed |
| 2️⃣ Many callers (`mode:many`) | heard in every channel | heard in every other channel |
| 3️⃣ One ↔ many (`mode:one_many`) | heard in every channel | heard in the owner's channel only |

**Priority mode** works with any of them, like a TeamSpeak whisper key: callers talk to their own channel as usual, and only what they say with Discord's priority key is relayed. Turn it on with `/start priority:True`, as the default in `/setup`, or with the button in `/status` during a raid. Setup: [priority mode](guides/teamspeak-alternative.md#whisper-style-calls-with-priority-mode).

## Set up in your server { #set-up }

Not sure which mode or how many speakers you need? The [setup planner](setup-planner.md) asks a few questions and lists your steps.

1. **Add the bot.** Hosted: the *Add the hosted bot* button at the top of this page. Self-hosted: see [Quick start](#quick-start-docker) below.
2. **Create the caller role** in Server Settings → Roles → Create Role, for example "Caller".
    - It needs **no permissions**: the bot only checks who holds it.
    - Give it to your **shot callers only**, not the whole raid. Everyone with the role is relayed, open microphones included.
    - The one exception is [priority mode](guides/teamspeak-alternative.md#whisper-style-calls-with-priority-mode): there the role needs **Priority Speaker**.
3. **Run `/setup`** (or `/start`). On a new server it opens a short wizard: pick the caller role, then the voice channel your shot caller talks in, then invite a first speaker bot. After you invite it the wizard moves on by itself and asks for its channel. Then **▶ Start raid** starts a first raid in Many Callers mode, so you hear right away that it works.
4. **More later.** Once a raid can start, `/setup` opens the full menu: **Bind Roles** (the caller role, and an optional manager role: without one, members with Manage Server can start and stop raids), **Add Speaker** and **Bind Speakers** for more channels.
5. **Raid night**: run `/start`, adding `mode:` to pick a [caller mode](#caller-modes). `/status` shows the raid, `/stop` ends it.
6. **Allies on another server** (optional): share the relay code from the start reply or `/status`. They set up their own server the same way and run `/start code:` with your code.

## Quick start (Docker)

```bash
docker run -d \
  -e DISCORD_OWNER_BOT_TOKEN=your-owner-token \
  -e DISCORD_SPEAKER_BOT_TOKEN_1=your-speaker-1-token \
  -e STORE_PATH=/data/store.yaml \
  -v $(pwd)/data:/data \
  sealbro/go-discord-caller
```

Then run `/setup` in your server to bind the capture role, manager role, owner channel, and speaker bots — no config files needed. Full instructions are in the [README on GitHub](https://github.com/sealbro/go-discord-caller#discord-app-setup).

### What setup looks like

`/setup` shows every bot and the channel it plays in, the roles, and the server language:

![The /setup panel: capture and manager roles, each bot bound to a voice channel, language and buttons](assets/screenshots/03-setup-overview.png){ width="480" loading=lazy }

**Bind Roles** picks who is relayed (capture role) and who may start and stop raids (manager role). Bots are never relayed, even with the capture role:

![Bind Roles: capture and manager role pickers](assets/screenshots/04-setup-bind-roles.png){ width="480" loading=lazy }

**Bind Speakers** turns each speaker bot on or off and gives it a voice channel:

![Bind Speakers: enable or disable each speaker and pick its voice channel](assets/screenshots/05-setup-bind-speakers.png){ width="560" loading=lazy }

`/start` then sends every speaker to its channel:

![The /start reply: voice raid started, 10 of 10 speakers joined their channels](assets/screenshots/02-raid-started.png){ width="560" loading=lazy }

## Built for gaming guilds

Your shot caller speaks once and every squad hears the call instantly — no repeating yourself across channels. It's tactical voice communication and multi-squad coordination for **PvP battles, guild wars, sieges, node wars, and competitive raids**, with cross-server voice relay to unite allied guilds under a single command.

## Works with your favorite games

A game-agnostic Discord voice command system — it works for any guild on any title, including **Throne and Liberty, World of Warcraft, Guild Wars 2, Black Desert Online, Albion Online, New World, and EVE Online**.

## Use cases

- **Gaming guilds & alliances** — a shotcaller's voice reaches every squad channel across allied servers during raids, sieges, node wars, and PvP.
- **Events & town halls** — broadcast one speaker to many listening rooms.
- **Cross-community relays** — link two or more Discord servers under a single voice command with a shared relay code.

## Learn more

- [How it works — voice flow diagrams](voice-flow.md)
- [Free shot-caller bot vs paid services](free-shot-caller-bot.md)
- [Building a Discord Caller (Voice Relay) Bot in Go](https://dev.to/sealbro/building-a-discord-caller-voice-relay-bot-in-go-5b9h)
- [Source code on GitHub](https://github.com/sealbro/go-discord-caller)
