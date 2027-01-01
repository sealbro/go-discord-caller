---
title: "Privacy Policy — go-discord-caller"
description: >-
  What the hosted go-discord-caller bot does with voice audio and Discord data:
  nothing is recorded, bindings are stored per server, and no user-level
  identifiers are exported in telemetry.
---

# Privacy Policy

**Last updated: 1 January 2027**

This policy covers the **hosted instance** of go-discord-caller: the bot
you invite from this site. If you run the software yourself, you are the
operator and this policy does not apply to your instance. See
[Self-hosting](#self-hosting) below.

go-discord-caller is a voice relay. It carries live audio from one voice channel
to others. Understanding one thing makes the rest of this policy easy to read:

!!! info "The bot is not a recorder"
    Voice audio is processed **in memory and in real time**, then discarded. It
    is never written to disk, never stored, and never sent anywhere except the
    Discord voice channels the server has bound as relay destinations.

## What the bot relays

While a session is running, audio from users holding the configured capture role
is decrypted, mixed and played back into the bound channels. These may include
channels **in other Discord servers**, if the server's administrators have joined
a relay session using a relay code.

If you are speaking in a channel a bot of this project has joined, assume you are
being relayed to the other channels in that session. Server administrators choose
those destinations. The bot has no way to inform every listener individually.
Use `/status` to see whether a raid is running, and leave the channel if you do
not wish to be relayed. The server's managers see its configuration there.

In a relay session, the managers of each server see the names of the other
servers in the session and how many of their callers are active or muted. They
never see those servers' members.

## What is stored

The bot keeps a small configuration file per Discord server. It contains:

- the server (guild) ID
- the speaker bots' user IDs, the voice channel bound to each, and whether each
  is enabled
- the role IDs chosen as the capture role and the manager role
- the server's relay code
- the server's pinned language, if one was set
- whether raids start in priority mode, if that default was turned on
- the raid mode `/start` uses by default, if one was picked in `/setup`

That is the complete list. **No human user IDs, no usernames, no message
content, and no audio** are stored. The data describes the server's setup, not
its people, and it exists so that settings survive a restart.

It is kept for as long as the bot is in the server. The file is encrypted at
rest (AES-256-GCM), and the key is kept apart from it. Removing the bot, or
asking for the entry to be deleted, removes it.

## What leaves the host

**Discord.** The bot is a Discord application, so everything it does passes
through Discord's own systems under
[Discord's Privacy Policy](https://discord.com/privacy).

**Monitoring.** The operator watches that the hosted bot is working: whether it
is online, how many raids run, how well audio gets through, how much the server
works. That monitoring data **never says anything about you**. It names only
servers and the project's own bots (server ID and name, channel ID, voice region,
which command was used, how much audio was relayed), never a member, a username or
what anyone said.

Where the bot needs to know whether an audio problem hits one speaker or
everybody, it counts *how many* speakers are affected and keeps no record of who.
An automated check in the [public source code](https://github.com/sealbro/go-discord-caller) keeps it that way.

The bot's **logs** work the same way: which server a raid started in, which of the
project's bots joined which channel, and errors. They name no member of your
server.

## This website

The site at gocaller.bot sets no cookies and runs no analytics script.

**Server log.** Each request is logged with the page and its query string, the
referring site, the visitor's country, the browser's user-agent string and the
response status. The log holds **no IP address**: the country comes from
Cloudflare, not from a lookup of your address. It is kept for a few weeks so the
operator can see which pages and links are used, and links posted elsewhere
carry a `utm_source` tag that names where they were posted. The buttons that add
the bot, here and on the bot lists that link to it, are logged the same way: they
pass through gocaller.bot on the way to Discord, which receives nothing extra from
it.

**Site monitoring.** Each request also leaves a short monitoring record of how long
the server took to answer: the page and its query string, the browser's
user-agent string, the response status and the reference number Cloudflare gave
the request. It holds no IP address either, and is kept for a few weeks.

**Cloudflare** sits in front of the site and handles every request, so it sees
your IP address under
[Cloudflare's Privacy Policy](https://www.cloudflare.com/privacypolicy/).

**GitHub.** The repository link in the header shows the star count, which your
browser fetches from GitHub's API under
[GitHub's Privacy Statement](https://docs.github.com/site-policy/privacy-policies/github-general-privacy-statement).

**YouTube.** Videos on the site load from YouTube (youtube-nocookie.com) only when
you press play. Until then the page loads nothing from YouTube. Once you press
play, YouTube receives your IP address under
[Google's Privacy Policy](https://policies.google.com/privacy).

Nothing on the site links a visit to a Discord account or server.

## Discord data the bot reads but does not keep

To do its job the bot reads, in memory only:

- which users are in a voice channel, so it knows who to capture and relay
- the roles of those users, to check them against the capture role
- the user ID of whoever runs a slash command, to check permissions
- whether a user in voice is speaking with Discord's priority key, while a
  raid runs

None of this is written to disk or exported.

## Your rights

If you are in the EU/EEA or UK, the GDPR gives you the right to access, correct,
export, restrict, object to, or erase personal data held about you.

In practice there is very little to exercise those rights against: the bot does
not store personal data about the members of a server. If you believe data about
you is held by the hosted instance, or you want a server's configuration entry
deleted, open an issue:

**[github.com/sealbro/go-discord-caller/issues](https://github.com/sealbro/go-discord-caller/issues)**

Please do not include personal information in a public issue beyond what is
needed to identify the server.

Requests are handled by the project maintainer, who acts as the data controller
for the hosted instance.

## Children

Discord requires its users to be at least 13, or older where local law demands
it. This bot is not directed at children and is not intended for anyone who is
not permitted to use Discord.

## Self-hosting

If you run your own instance, you control it, and you are the data controller for
whatever it processes. Two settings are worth knowing:

- `OTEL_ENDPOINT` decides whether telemetry is exported at all. Leave it empty
  and nothing leaves your host.
- `LOG_LEVEL` at `debug` emits additional diagnostic lines that include numeric
  Discord user IDs. The default, `info`, does not.

## Changes

Material changes to this policy will be reflected here with a new date above. The
page's history is public in the
[repository](https://github.com/sealbro/go-discord-caller/commits/main/misc/website/privacy.md).
