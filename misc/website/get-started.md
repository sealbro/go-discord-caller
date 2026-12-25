---
title: "Get Started: Set Up the Discord Shot Caller & Voice Relay Bot"
description: >-
  Set up GoCaller, the free Discord shot caller and voice relay bot, in your
  server in 3 minutes: add the bot, create the caller role, run /setup and start
  a raid. The same steps for the hosted bot and for self-hosting.
---

# Get started: set up GoCaller in your server

**GoCaller** captures your **shot caller's** voice and **broadcasts it live to every squad channel**, in one Discord server or across allied servers. These steps are the same for the hosted bot and for a [self-hosted](self-host.md) one.

[:simple-discord: Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038){ .md-button .md-button--primary }
[:material-server: Self-host it](self-host.md){ .md-button }

*The hosted bot is free to use and has 10 speaker bots (more on request), see the [terms](terms.md). Self-hosting is free under the Elastic License 2.0, with unlimited speakers and servers.*

## Set up in your server { #set-up }

The whole setup in 3 minutes, from adding the bot to the first raid:

<div class="gdc-video-box" markdown="0">
  <a class="gdc-video" data-yt="FXgDSenmbPI" href="https://youtu.be/FXgDSenmbPI" aria-label="Play the 3 minute setup guide">
    <img src="../assets/video/setup-guide.jpg" alt="Setup guide: set up a Discord shot caller bot in 3 minutes" loading="lazy" width="1280" height="720"><span class="gdc-video__play" aria-hidden="true"></span>
  </a>
</div>

Not sure which mode or how many speakers you need? The [setup planner](setup-planner.md) asks a few questions and lists your steps.

1. **Add the bot.** Hosted: the *Add the hosted bot* button at the top of this page. Self-hosted: run your own bots first, see [Self-host](self-host.md), then go on from step 2.
2. **Create the caller role** in Server Settings → Roles → Create Role, for example "Caller".
    - It needs **no permissions**: the bot only checks who holds it.
    - Give it to your **shot callers only**, not the whole raid. Everyone with the role is relayed, open microphones included.
    - The one exception is [priority mode](guides/teamspeak-alternative.md#whisper-style-calls-with-priority-mode): there the role needs **Priority Speaker**.
3. **Run `/setup`** (or `/start`). On a new server it opens a short wizard: pick the caller role, then the voice channel your shot caller talks in, then invite a first speaker bot. After you invite it the wizard moves on by itself and asks for its channel. Then **▶ Start raid** starts a first raid in Squad callers mode, so you hear right away that it works.
4. **More later.** Once a raid can start, `/setup` opens the full menu: **Bind Roles** (the caller role, and an optional manager role: without one, members with Manage Server can start and stop raids), **Add Speaker** and **Bind Speakers** for more channels.
5. **Raid night**: run `/start`. It uses the server's default [caller mode](modes.md), and `mode:` picks another one for this raid. `/status` shows the raid, `/stop` ends it.
6. **Allies on another server** (optional): share the relay code from the start reply or `/status`. They set up their own server the same way and run `/start code:` with your code.


## Caller modes { #caller-modes }

The mode decides who hears whom: **One shot caller** (the default, a broadcast), **Squad callers** (everyone hears everyone) or **Lead and squads** (squads report to the lead). Pick the default in `/setup`, or another one in `/start` for a single raid. Each mode in 30 seconds:

<div class="gdc-video-row" markdown="0">
  <figure>
    <div class="gdc-video-box gdc-video-box--short">
      <a class="gdc-video" data-yt="i9ITqqCIzEo" href="https://youtube.com/shorts/i9ITqqCIzEo" aria-label="Play the One shot caller video">
        <img src="../assets/video/mode-one.jpg" alt="One shot caller: every squad hears one call" loading="lazy" width="540" height="960"><span class="gdc-video__play" aria-hidden="true"></span>
      </a>
    </div>
    <figcaption>One shot caller, every squad hears one call</figcaption>
  </figure>
  <figure>
    <div class="gdc-video-box gdc-video-box--short">
      <a class="gdc-video" data-yt="s0j2W7hNqxQ" href="https://youtube.com/shorts/s0j2W7hNqxQ" aria-label="Play the Squad callers video">
        <img src="../assets/video/mode-squads.jpg" alt="Squad callers: plus priority mode" loading="lazy" width="540" height="960"><span class="gdc-video__play" aria-hidden="true"></span>
      </a>
    </div>
    <figcaption>Squad callers, plus priority mode</figcaption>
  </figure>
  <figure>
    <div class="gdc-video-box gdc-video-box--short">
      <a class="gdc-video" data-yt="Lk98bTgDp6k" href="https://youtube.com/shorts/Lk98bTgDp6k" aria-label="Play the Lead and squads video">
        <img src="../assets/video/mode-lead.jpg" alt="Lead and squads: no cross-talk" loading="lazy" width="540" height="960"><span class="gdc-video__play" aria-hidden="true"></span>
      </a>
    </div>
    <figcaption>Lead and squads, no cross-talk</figcaption>
  </figure>
</div>

More details, with diagrams, priority mode and allied servers: [Caller modes](modes.md).

## What setup looks like

`/setup` shows every bot and the channel it plays in, the roles, and the server language:

![The /setup panel: capture and manager roles, each bot bound to a voice channel, language and buttons](assets/screenshots/03-setup-overview.png){ width="480" loading=lazy }

**Bind Roles** picks who is relayed (capture role) and who may start and stop raids (manager role). Bots are never relayed, even with the capture role:

![Bind Roles: capture and manager role pickers](assets/screenshots/04-setup-bind-roles.png){ width="480" loading=lazy }

**Bind Speakers** turns each speaker bot on or off and gives it a voice channel:

![Bind Speakers: enable or disable each speaker and pick its voice channel](assets/screenshots/05-setup-bind-speakers.png){ width="560" loading=lazy }

`/start` then sends every speaker to its channel:

![The /start reply: voice raid started, 10 of 10 speakers joined their channels](assets/screenshots/02-raid-started.png){ width="560" loading=lazy }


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
