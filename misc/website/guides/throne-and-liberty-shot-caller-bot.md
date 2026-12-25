---
title: "Throne and Liberty Shot Caller Bot for Discord"
description: >-
  Relay your Throne and Liberty shot caller's voice live to every squad channel on Discord. Free hosted bot or self-hosted; works across servers, with DAVE end-to-end encryption.
keywords: >-
  throne and liberty voice bot, throne and liberty shot caller bot, throne and liberty discord voice relay, tl guild war discord bot, discord shot caller bot, discord voice relay bot
---

# Throne and Liberty Shot Caller Bot for Discord

**go-discord-caller** relays your shot caller's voice live to every squad voice channel, across one or many Discord servers. It is built for Throne and Liberty guild wars and sieges, and works the same for any game.

[:simple-discord: Add the hosted bot](https://discord.com/discovery/applications/1484911601210495038){ .md-button .md-button--primary }
[:material-github: Self-host it](https://github.com/sealbro/go-discord-caller){ .md-button }

*The hosted bot is free to use and has a limited number of speakers; at peak times, when load is high, capacity may be limited ([terms](../terms.md)). Self-hosting is free under the Elastic License 2.0 with unlimited speakers and servers.*

## The problem

Large Throne and Liberty fights are decided by who hears the call first. Guild wars and castle sieges split a guild into parties that each sit in their own voice channel, and the shot caller has to reach all of them at once.

## What you get

- Guild wars: one caller, every party hears the same timing.
- Sieges with allied guilds: link servers with a relay code so allies hear the same call.
- Several leaders: conference mode lets party leaders talk to each other without echo.
- **Priority mode:** callers coordinate their own party as usual and use Discord's priority key when every party must hear the call.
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
