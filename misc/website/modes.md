---
title: "Caller Modes: Who Hears Whom in GoCaller"
description: >-
  The three caller modes of the GoCaller Discord shot caller bot: One shot
  caller, Squad callers and Lead and squads, plus priority mode and allied
  servers. Who hears whom in each, with 30 second videos.
---

# Caller modes: who hears whom

## Who hears whom

Who hears who depends on the mode (🟢 solid = can hear, 🔇 red dashed = cannot hear).

```mermaid
---
config:
  look: classic
  layout: dagre
---
flowchart TB
    subgraph M1["1️⃣ One shot caller (default)"]
        direction LR
        O1["🎙️ Owner"] -->|"🟢 hears"| A1["🔊 Speaker 1"]
        O1 -->|"🟢 hears"| B1["🔊 Speaker 2"]
        A1 -.->|"🔇 can't"| O1
        B1 -.->|"🔇 can't"| O1
        A1 -.->|"🔇 can't"| B1
    end

    subgraph M2["2️⃣ Squad callers"]
        direction LR
        O2["🎙️ Owner"] <-->|"🟢"| A2["🔊 Speaker 1"]
        O2 <-->|"🟢"| B2["🔊 Speaker 2"]
        A2 <-->|"🟢"| B2
    end

    subgraph M3["3️⃣ Lead and squads"]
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

## Pick a mode

Pick the server's default mode in `/setup`, or choose another one in `/start` with `mode:` for a single raid.

## Each mode in 30 seconds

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

All of them in one playlist: [GoCaller modes in 30 seconds](https://www.youtube.com/playlist?list=PLRNIwas9pQD8).

The same in one table. A *caller* is a member with the capture role; everyone else is never relayed.

| Mode | Caller in the owner's channel | Caller in a speaker's channel |
|---|---|---|
| 1️⃣ One shot caller | heard in every channel | not relayed |
| 2️⃣ Squad callers | heard in every channel | heard in every other channel |
| 3️⃣ Lead and squads | heard in every channel | heard in the owner's channel only |

## Priority mode

**Priority mode** works with any of them, like a TeamSpeak whisper key: callers talk to their own channel as usual, and only what they say with Discord's priority key is relayed. Turn it on as the default in `/setup`, or with the button in `/status` during a raid. Setup: [priority mode](guides/teamspeak-alternative.md#whisper-style-calls-with-priority-mode).


## Allied servers

Allies on another server join your raid with your relay code (`/start code:`). By default they only listen. When both servers pick **Squad callers** or **Lead and squads**, the allies' callers are heard back too.

Next: [set up the bot in your server](get-started.md#set-up), or let the [setup planner](setup-planner.md) pick a mode for you.
