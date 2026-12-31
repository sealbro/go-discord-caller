---
title: "Free Shotcaller Bot for Discord vs Paid Shot-Caller Services"
description: >-
  Why pay a monthly subscription for a Discord shot caller bot? go-discord-caller
  is a free, source-available, self-hosted alternative to paid shot-caller services —
  unlimited servers and speakers when self-hosted, full conference mode, and DAVE end-to-end
  encryption, with no plan tiers.
keywords: >-
  free shot caller bot, source-available shot caller bot, self-hosted shot caller bot,
  paid shot caller alternative, discord shot caller bot, free shotcaller bot,
  discord shotcaller bot, self-hosted discord voice relay,
  discord voice coordination bot, free discord voice relay
---

# A Free Shotcaller Bot vs Paid Shot-Caller Services

Most Discord shot-caller and shotcaller bots are paid, hosted services — a "speak once, reach every squad" workflow gated behind a monthly subscription, with tiers that cap how many servers and parties you can use. **go-discord-caller** gives you the same workflow for free: it's source-available and self-hosted, so you run it with your own Discord bot tokens with no plan tiers, no party limits, and end-to-end encrypted audio. The free hosted bot has 10 speaker bots, and more can be added on request.

[:simple-discord: Add the hosted bot](https://gocaller.bot/directory/free-bot/){ .md-button .md-button--primary }

*The hosted bot is free to use, see the [terms](terms.md). The software itself is free to self-host under the Elastic License 2.0 — self-hosting has no fee, now or later.*
[:material-github: Self-host it (GitHub)](https://github.com/sealbro/go-discord-caller){ .md-button }

## Comparison

| Feature | go-discord-caller | Typical paid shot-caller service |
|---|---|---|
| **Price** | ✅ Free to self-host (Elastic License 2.0) | 💸 Monthly subscription (tiered) |
| **Servers** | ✅ Unlimited when self-hosted (inter-guild relay) | ⚠️ Usually capped by plan |
| **Speaker channels / parties** | ✅ Unlimited when self-hosted (one speaker bot per channel); the hosted bot has 11, more on request | ⚠️ Usually capped by plan |
| **Hosting** | ✅ Self-hosted — you own the data | ☁️ Managed SaaS |
| **Caller modes** | ✅ One shot caller, Lead and squads, Squad callers (full conference with mix-minus) | ➖ Typically one-way broadcast |
| **Priority key** | ✅ Priority mode: talk to your own channel, use Discord's priority key to reach every squad | ❓ Varies |
| **Permissions** | ✅ Never asks for Administrator | ⚠️ Some ask for Administrator |
| **Encryption** | ✅ DAVE end-to-end encrypted voice | ❓ Varies / often unstated |
| **Localization** | ✅ 15 languages | ❌ Often English only |
| **Source code** | ✅ Open on GitHub | 🔒 Closed |

> Capabilities of paid services vary by provider and plan; check each vendor for current details.

## Why teams switch from paid services

- **No subscription** — host it once and run as many relays as you want.
- **No server or party caps when self-hosted** — relay across any number of Discord servers with as many speaker channels as you bind. The hosted bot has 10 speaker bots, and more can be added on request.
- **Full conference mode** — not just one-way broadcast: everyone can hear everyone with mix-minus echo prevention (**Squad callers** mode).
- **Whisper-style calls** — priority mode keeps a caller's party talk in their own channel and relays only what they say with Discord's priority key.
- **Privacy** — self-hosted with DAVE end-to-end encryption; your audio never sits on a third-party service.

## Use cases

- **Gaming guilds and alliances**: a shot caller's voice reaches every squad channel, across allied servers too, in raids, sieges, node wars and PvP. It works in any game, including Throne and Liberty, World of Warcraft, Guild Wars 2, Black Desert Online, Albion Online, New World and EVE Online.
- **Events and town halls**: one speaker broadcast to many listening rooms.
- **Cross-community relays**: two or more Discord servers linked under one voice command with a shared relay code.

## Is self-hosting hard?

No. It's a single Docker container:

```bash
docker run -d \
  -e DISCORD_OWNER_BOT_TOKEN=your-owner-token \
  -e DISCORD_SPEAKER_BOT_TOKEN_1=your-speaker-1-token \
  -e STORE_PATH=/data/store.yaml \
  -v $(pwd)/data:/data \
  sealbro/go-discord-caller
```

Create one owner bot and one or more speaker bots in the [Discord Developer Portal](https://discord.com/developers/applications), drop the tokens in, and run `/setup` in your server. Prefer not to host at all? Use the [hosted bot](https://gocaller.bot/invite/free-bot/) instead.

See the [full setup guide on GitHub](https://github.com/sealbro/go-discord-caller#discord-app-setup) and [how it works](voice-flow.md).
