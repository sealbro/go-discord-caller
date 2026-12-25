---
title: "Albion Online Shot Caller Bot for Discord"
description: >-
  Relay your Albion Online shot caller's voice live to every squad channel on Discord. Free hosted bot or self-hosted; works across servers, with DAVE end-to-end encryption.
keywords: >-
  albion online voice bot, albion online shot caller discord bot, albion online zvz voice relay, albion alliance discord voice, discord shot caller bot, discord voice relay bot
---

# Albion Online Shot Caller Bot for Discord

**go-discord-caller** relays your shot caller's voice live to every squad voice channel, across one or many Discord servers. It is built for Albion Online ZvZ and guild-vs-guild fights, and works the same for any game.

[:simple-discord: Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038){ .md-button .md-button--primary }
[:material-github: Self-host it](https://github.com/sealbro/go-discord-caller){ .md-button }

*The hosted bot is free to use and has a limited number of speakers; at peak times, when load is high, capacity may be limited ([terms](../terms.md)). Self-hosting is free under the Elastic License 2.0 with unlimited speakers and servers.*

## The problem

Albion Online zerg fights put a whole alliance on the same target while parties spread across channels. A shot caller speaking in one channel needs every party to hear the same calls, even when parties sit in different Discord servers.

## What you get

- ZvZ: one caller, all parties in sync.
- Alliance fights across several guild servers via a shared relay code.
- Callers and party leaders in one conference with no echo.
- **Priority mode:** the caller coordinates their own party as usual and uses Discord's priority key for calls every party must hear.
- **No client software:** members use Discord only. No overlay and no extra app.
- **Never asks for Administrator:** only the voice and slash command permissions it uses.
- **Encrypted audio:** DAVE end-to-end encrypted voice.
- **15 languages:** slash commands and setup UI.

## Set it up in a few minutes

1. [Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038) to your server, or [self-host it](https://github.com/sealbro/go-discord-caller).
2. Run `/setup` → **Bind Roles**: pick the capture role (who is relayed) and, optionally, a manager role (who may start raids; Manage Server is enough without one).
3. Bind the owner bot to the command channel, add speaker bots with **Add Speaker**, and bind each one to a squad voice channel.
4. Join the command channel and run `/start`. Anyone with the capture role who speaks is heard in every bound squad channel. The **Stop** button on the start message ends the raid.

Need more than one caller? Pick **Squad callers**, a conference where everyone hears everyone except themselves (mix-minus). Want squads to stay silent toward each other? Pick **Lead and squads**. Set the server's default mode in `/setup`, or choose one in `/start` for a single raid. Details: [how it works](../voice-flow.md).

Want callers to talk to their own channel and reach everyone only on a key? Turn on priority mode as the default in `/setup`, or switch it during a raid with the button in `/status`. Setup: [priority mode](teamspeak-alternative.md#whisper-style-calls-with-priority-mode).

## Related

- [Free vs paid shot-caller bots](../free-shot-caller-bot.md)
- [TeamSpeak and Mumble alternative](teamspeak-alternative.md)
- [Can a Discord bot be in multiple voice channels?](bot-in-multiple-voice-channels.md)
- [Audio latency](../latency.md)
