---
title: "Private Voice Channels: How to Let the Shot Caller Bots In"
description: >-
  A speaker bot cannot join a private voice channel until the channel lets it in.
  Four ways to fix it, with steps for desktop and mobile: the bot's role, each bot,
  a role the channel already allows, or the whole category.
keywords: >-
  discord bot cannot join private voice channel, discord bot missing permissions voice,
  discord channel permission override bot, discord bot view channel connect speak,
  shot caller bot private channel
---

# Private voice channels

A private channel hides itself from everyone, and the bots are included. Giving
the bots permissions when you added them is not enough: the channel's own
settings come later and win. Until the channel lets a bot back in, the bot cannot
see or join it, and `/start` refuses to begin the raid and names each bot that
cannot use its channel.

Every bot needs three permissions in its own channel: **View Channel**,
**Connect** and **Speak**. That means each speaker bot in its squad channel, and
the owner bot in the channel the callers use.

## Why the permissions from the invite are not enough

Discord works out what a bot may do in a channel in this order, and each step
overrides the one before:

| Step | Comes from | In a private channel |
|---|---|---|
| 1 | The bot's roles, for the whole server (set when it was added) | View Channel allowed |
| 2 | The channel's setting for `@everyone` | **View Channel denied**: this is what makes it private |
| 3 | The channel's setting for one of the bot's roles | Nothing yet: **fix 1, 3 or 4 adds it** |
| 4 | The channel's setting for the bot itself | Nothing yet: **fix 2 adds it** |

Any of the fixes below gives the channel a step 3 or 4 that allows the bot back
in. Pick the one that fits how your server is set up. You need the **Manage
Channels** or **Manage Roles** permission yourself.

## Fix 1: add the bot's role to the channel

Best for a few channels. Every bot comes with a role of its own, named after the
bot, which Discord created when it was added.

**Desktop:**

1. Right-click the voice channel → **Edit Channel** → **Permissions**.
2. Under **Advanced permissions**, click **+** next to **Roles/Members**.
3. Pick the bot's role, the one with the bot's name.
4. Set **View Channel**, **Connect** and **Speak** to allow (green tick).
5. **Save Changes**.

**Mobile:** long-press the channel → **Edit Channel** → **Permissions** → **Add
a role or member** → pick the bot's role → allow the same three → save.

Repeat for each squad channel with its own speaker bot, and for the callers'
channel with the owner bot.

## Fix 2: add the bot itself to the channel

The same steps as fix 1, but in step 3 pick the bot under **Members** instead
of its role. Useful when you want to see at a glance which bot belongs to which
channel.

## Fix 3: give the bots a role the channel already allows

Best when your squad channels are already open to a role, for example a
**Squad 3** role that every member of that squad has. Give that role to the
squad's speaker bot as well:

1. **Server Settings** → **Members**, find the speaker bot.
2. Click **+** next to its roles and add the squad role.

The bot now passes the channel's setting for that role, and nothing on the
channel changes. Your own highest role has to be above the role you hand out.

## Fix 4: allow the bots on the category

Best when all squad channels sit in one category. Add the bots' roles to the
**category** once, the same way as fix 1 (right-click the category → **Edit
Category** → **Permissions**). Channels that are synced with the category take
the setting over. A channel that shows "not synced" keeps its own settings:
either sync it or add the bot to it directly.

## Check the fix

Run `/start` again. If a bot still cannot use its channel, the raid does not
start and the reply names that bot and its channel. A raid that starts means
every bot got in. Nothing needs restarting.

## Things to avoid

- **Do not give the bots Administrator.** It skips every channel setting, so it
  "works", but it gives the bots far more than they need. Each bot only needs the
  three voice permissions in its own channel.
- **A red cross on the bot itself.** A channel setting for the bot as a member
  (step 4) beats every role setting. If fix 1 or 3 does not help, look for the
  bot under **Members** in that channel's permissions and remove its red
  crosses.

See [bot permissions](permissions.md) for everything the bots ask for, and
[troubleshooting](troubleshooting.md) when a channel is still silent.
