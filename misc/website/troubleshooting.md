---
title: "Troubleshooting: No Sound or Choppy Audio from the Shot Caller Bot"
description: >-
  Nobody hears the caller, one squad channel is silent, or the audio is choppy or late?
  Check the usual causes first, then read Discord's voice debug panel to see where the problem is.
keywords: >-
  discord bot no sound, discord voice bot not working, shot caller bot no audio,
  discord voice choppy, discord voice debug panel, discord voice lag, discord packet loss
---

# Troubleshooting

Start with the symptom you have. Most problems come from one setting, and the bot's `/status` shows most of them.

## Nobody hears the caller

1. **Priority mode is on.** `/status` shows **Priority mode: on** while a raid runs. In priority mode a caller is relayed only while speaking with Discord's priority key (Voice Activity Priority or Push to Talk (Priority)). Speaking normally is not relayed. Turn it off with the priority button on `/status`, or start the next raid with `/start priority:False`. Priority keybinds exist only in Discord's desktop app, so a caller on a phone is never relayed in priority mode.
2. **The caller lacks the capture role.** Only members with the capture role chosen in `/setup` → **Bind Roles** are relayed. Check the role on the caller, not on yourself.
3. **The caller is not in the command channel.** The owner bot listens only in its own voice channel. Join that channel to call.
4. **The caller is a bot.** Bot accounts are never relayed.
5. **The raid stopped by itself.** If no caller speaks to anyone for a while, the raid ends to free the speaker bots. A caller who pressed **Mute me** in `/status` counts as not speaking. Run `/start` again. When self-hosting, `SESSION_IDLE_TIMEOUT` sets the wait (10 minutes by default, `0` turns it off).

## One squad channel is silent

1. **The speaker bot was disconnected.** During a raid a speaker bot that leaves its channel, is moved or loses its voice connection is put back by itself, usually within a few seconds. If it stays out, check `/status`.
2. **The speaker bot cannot join or speak in that channel.** It needs **View Channel**, **Connect** and **Speak** there. A private channel takes them away until it lets the bot back in: see [private voice channels](private-channels.md).
3. **The speaker is turned off.** In `/setup` → **Bind Speakers** each speaker has an on/off toggle and a channel.

## The audio is choppy, robotic or late

Discord's own voice panel shows what your client receives, so it tells you whether the problem is on the bot's side or on someone's connection.

**Open it:** in the desktop app, while in the voice channel, click **Voice Connected** at the bottom left, then **Debug**. Under **Inbound**, find the stream from the speaker bot (or from the owner bot, if you are in the command channel).

| Field | Healthy | If not |
|---|---|---|
| Decrypt Failures | 0, or not rising | Voice encryption between you and the bot is failing. Leave and rejoin the channel. If it keeps rising for everyone, tell us. |
| Decoding PLC | low, rising slowly | Packets are lost on the way to you. Discord fills the gaps, which sounds robotic. |
| Jitter | a few ms | Packets arrive unevenly. Discord buffers more to smooth it, which adds delay. |
| Delay Estimate | under 150 ms | Above about 300 ms the call feels late. |
| Accelerate Rate | low | Audio arrived in bursts and Discord sped it up to catch up. |

Then compare with someone else in the same channel:

- **Only you hear it badly:** the problem is your connection. Check **Connection** → **Average ping** and **Outbound packet loss rate** in the same panel.
- **Everyone in every channel hears it badly:** the problem is the caller's connection, or the bot. Ask the caller to open the same panel in the command channel and check **Outbound packet loss rate** and **Last ping**. A caller on a busy or wireless connection sends audio in bursts, and the bot drops the oldest of those frames so the call stays live instead of falling behind.
- **Everyone in one channel hears it badly:** check that channel's speaker bot in `/status`. If it keeps dropping, tell us.

For how much delay the relay adds and where it comes from, see [audio latency](latency.md).

## Still stuck?

Open an issue on [GitHub](https://github.com/sealbro/go-discord-caller/issues) with what you heard, which mode you started, and what `/status` showed. Do not paste server or user IDs.
