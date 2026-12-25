---
title: "TeamSpeak and Mumble Alternative: Shot Calling on Discord"
description: >-
  Run shot calling inside Discord instead of a separate TeamSpeak or Mumble server.
  A voice relay bot sends one caller to many squad channels, across servers, and
  priority mode works like a whisper or shout key.
keywords: >-
  teamspeak alternative, mumble alternative, discord instead of teamspeak, discord shot caller bot,
  guild voice comms without teamspeak, teamspeak whisper on discord, mumble shout on discord
---

# TeamSpeak and Mumble alternative for shot calling

Many guilds keep a separate TeamSpeak or Mumble server only because Discord makes it awkward to talk to many channels at once. With a relay bot you can keep calls inside Discord.

## What changes

| | Separate voice server | Discord with go-discord-caller |
|---|---|---|
| Extra app and login | Yes | No, members already use Discord |
| One voice to many channels | One big room | Caller speaks once, each squad channel hears it |
| Allied guilds | Share one server | Each guild keeps its own server; link with a relay code |
| Many callers | Everyone in one room | **Squad callers** mode: a conference with mix-minus (no echo) |
| Squad talk vs. calls to everyone | A whisper or shout key reaches other channels | Priority mode: talk to your own channel as usual, press Discord's priority key to reach every squad |
| Hosting | You run the server | Hosted bot, or self-host with Docker |

## Whisper-style calls with priority mode

On TeamSpeak or Mumble a commander talks to their own channel and holds a whisper or shout key to reach the others. Priority mode does the same on Discord: callers chat with their own channel as usual, and only what they say with Discord's priority key on is relayed to every squad channel. While they do, Discord also lowers everyone else in their channel.

1. Server Settings → Roles → the capture role → turn on **Priority Speaker**.
2. Each caller adds a keybind in User Settings → Keybinds: **Voice Activity Priority** (press, then speak) or **Push to Talk (Priority)** (hold while speaking).
3. Make it the server default in `/setup`, or turn it on or off during a raid with the button in `/status`.

Priority keybinds exist only in Discord's desktop app, so callers on a phone are not relayed while priority mode is on.

## Where a dedicated server is still better

Be realistic: if your community wants positional audio, a client-side overlay, or its own server rules, a dedicated voice server can still fit. The relay bot is for guilds that already use Discord and want one clear voice at the front.

## Set it up in a few minutes

1. [Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038) to your server, or [self-host it](https://github.com/sealbro/go-discord-caller).
2. Run `/setup` → **Bind Roles**: pick the capture role (who is relayed) and, optionally, a manager role (who may start raids; Manage Server is enough without one).
3. Bind the owner bot to the command channel, add speaker bots with **Add Speaker**, and bind each one to a squad voice channel.
4. Join the command channel and run `/start`. Anyone with the capture role who speaks is heard in every bound squad channel. The **Stop** button on the start message ends the raid.

Need more than one caller? Pick **Squad callers**, a conference where everyone hears everyone except themselves (mix-minus). Want squads to stay silent toward each other? Pick **Lead and squads**. Set the server's default mode in `/setup`, or choose one in `/start` for a single raid. Details: [how it works](../voice-flow.md).

*The hosted bot is free to use and has a limited number of speakers; at peak times, when load is high, capacity may be limited ([terms](../terms.md)). Self-hosting is free under the Elastic License 2.0 with unlimited speakers and servers.*

[Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038){ .md-button .md-button--primary }
