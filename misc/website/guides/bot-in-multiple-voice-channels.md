---
title: "Can a Discord Bot Be in Multiple Voice Channels?"
description: >-
  A Discord bot holds one voice connection per server, so reaching many channels
  takes one bot per channel. Here is how a speaker-bot pool relays one caller to many channels.
keywords: >-
  can a discord bot be in multiple voice channels, discord bot join multiple voice channels,
  discord bot voice limit, discord voice relay bot, discord broadcast voice to multiple channels
---

# Can a Discord bot be in multiple voice channels?

A bot can be in one voice channel per server at a time. It can be connected to voice in several different servers at once, but not in two channels of the same server.

## So how do you reach many channels?

Use one bot per channel. go-discord-caller keeps a **pool of speaker bots**: the owner bot listens in the command channel, and each speaker bot sits in one squad channel and plays the audio back.

1. The owner bot captures audio from members who hold the capture role.
2. The audio is relayed in real time to every bound speaker bot.
3. Each speaker bot plays it in its own channel.

For other servers, a relay code links the guilds so the same call reaches allied channels too.

## Can members talk back?

Yes. **Squad callers** mode is a conference where everyone hears everyone except themselves (mix-minus), and **Lead and squads** lets the caller hear the squads while squads hear only the caller.

Want callers to chat with their own squad and reach everyone only on purpose? Turn on priority mode (the default in `/setup`, or the button in `/status` during a raid): a caller is relayed only while speaking with Discord's priority key, like a whisper key on TeamSpeak. Setup: [priority mode](teamspeak-alternative.md#whisper-style-calls-with-priority-mode).

## Set it up in a few minutes

1. [Add the hosted bot](https://gocaller.bot/directory/guide-bot-in-multiple-voice-channels/) to your server, or [self-host it](https://github.com/sealbro/go-discord-caller).
2. Run `/setup` → **Bind Roles**: pick the capture role (who is relayed) and, optionally, a manager role (who may start raids; Manage Server is enough without one).
3. Bind the owner bot to the command channel, add speaker bots with **Add Speaker**, and bind each one to a squad voice channel.
4. Join the command channel and run `/start`. Anyone with the capture role who speaks is heard in every bound squad channel. The **Stop** button on the start message ends the raid.

Need more than one caller? Pick **Squad callers**, a conference where everyone hears everyone except themselves (mix-minus). Want squads to stay silent toward each other? Pick **Lead and squads**. Set the server's default mode in `/setup`, or choose one in `/start` for a single raid. Details: [how it works](../voice-flow.md).

*The hosted bot is free to use and has a limited number of speakers; at peak times, when load is high, capacity may be limited ([terms](../terms.md)). Self-hosting is free under the Elastic License 2.0 with unlimited speakers and servers.*

[How it works](../voice-flow.md){ .md-button }
