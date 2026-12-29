---
title: "Self-Host the Discord Shot Caller & Voice Relay Bot (Docker)"
description: >-
  Self-host GoCaller, the free Discord shot caller and voice relay bot written
  in Go: run it in Docker with your own bot tokens, unlimited speaker bots and
  servers, and Discord's DAVE end-to-end encryption.
---

# Self-host the shot caller bot

Prefer not to run anything? The [hosted bot](https://discord.com/discovery/applications/1484911601210495038) is free and has 10 speaker bots. Self-hosting is free too, under the Elastic License 2.0, with as many speaker bots and servers as you want.

[:material-github: View on GitHub](https://github.com/sealbro/go-discord-caller){ .md-button }

## Why self-host

[Free vs paid shot-caller bots →](free-shot-caller-bot.md){ .md-button }

- **Free to self-host (Elastic License 2.0)** — no monthly fee, no trial wall.
- **Unlimited servers & speakers when self-hosted** — inter-guild relay across any number of Discord servers; one speaker bot per voice channel, as many as you want. The hosted bot has 10 speaker bots, and more can be added on request.
- **Three caller modes**: One shot caller (broadcast), Lead and squads (hub-and-spoke), or Squad callers (full conference with mix-minus echo prevention).
- **End-to-end encrypted audio** — uses Discord's DAVE E2EE voice protocol via [godave / libdave](https://github.com/disgoorg/godave).
- **Self-hosted & private** — runs in Docker; bindings persist in a YAML store you control.
- **Localized** — slash commands and setup UI in 15 languages (English, Español, Deutsch, Français, Italiano, Português, Polski, Русский, Українська, Türkçe, Tiếng Việt, 日本語, 한국어, 简体中文, 繁體中文).


## Quick start (Docker)

```bash
docker run -d \
  -e DISCORD_OWNER_BOT_TOKEN=your-owner-token \
  -e DISCORD_SPEAKER_BOT_TOKEN_1=your-speaker-1-token \
  -e STORE_PATH=/data/store.yaml \
  -e STORE_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
  -v $(pwd)/data:/data \
  sealbro/go-discord-caller
```

Create the owner bot and one speaker bot per squad channel in the Discord Developer Portal first: the [README on GitHub](https://github.com/sealbro/go-discord-caller#discord-app-setup) walks through it. Every environment variable, with its default and what each value costs, is in [Configuration](https://github.com/sealbro/go-discord-caller/blob/main/docs/CONFIGURATION.md).

`STORE_ENCRYPTION_KEY` is optional: with it, the setup file is encrypted at rest. Generate the key once and keep it, because the file cannot be read without it. In a real deployment put it in your secrets store rather than on the command line.

Then [set up your server](get-started.md#set-up) the same way as with the hosted bot: `/setup` binds the roles, the shot caller's channel and the speaker bots, with no config files.
