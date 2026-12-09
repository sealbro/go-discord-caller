---
title: "Setup Planner: Pick a Caller Mode and Count Your Speaker Bots"
description: >-
  Answer a few questions and get the exact steps to set up the go-discord-caller
  shot caller bot in your Discord server: which caller mode, how many speaker
  bots, which role to create, and how to bring in allied servers.
keywords: >-
  discord shot caller setup, discord voice relay setup, how many speaker bots,
  discord caller role, shot caller bot guide
---

# Setup planner

Five short questions, one at a time. Your setup steps come at the end. The page works in your browser and sends nothing anywhere.

<form id="gdc-planner" class="gdc-planner">
  <ol class="gdc-planner-progress">
    <li><button type="button" data-goto="1" aria-label="Step 1: goal">1</button><span>Goal</span></li>
    <li><button type="button" data-goto="2" aria-label="Step 2: when callers are heard">2</button><span>Talk</span></li>
    <li><button type="button" data-goto="3" aria-label="Step 3: channels">3</button><span>Channels</span></li>
    <li><button type="button" data-goto="4" aria-label="Step 4: allies">4</button><span>Allies</span></li>
    <li><button type="button" data-goto="5" aria-label="Step 5: bot">5</button><span>Bot</span></li>
    <li><button type="button" data-goto="6" aria-label="Your steps">✓</button><span>Your steps</span></li>
  </ol>
  <fieldset data-step="1">
    <legend>What do you want?</legend>
    <label><input type="radio" name="mode" value="one" checked> One shot caller is heard in every channel</label>
    <label><input type="radio" name="mode" value="many"> Callers in every channel hear each other</label>
    <label><input type="radio" name="mode" value="one_many"> A leader talks to all squads, each squad talks only to the leader</label>
  </fieldset>
  <fieldset data-step="2">
    <legend>When should a caller be heard in the other channels?</legend>
    <label><input type="radio" name="talk" value="always" checked> Whenever they talk</label>
    <label><input type="radio" name="talk" value="priority"> Only while holding a second key, like a whisper key: their own channel still hears them as usual</label>
    <p class="gdc-planner-hint" data-talk-hint>⚠️ The second key needs Discord's desktop app: callers on a phone or in a browser can't press it.</p>
  </fieldset>
  <fieldset data-step="3">
    <legend>How many voice channels in total, the shot caller's included?</legend>
    <div class="gdc-planner-slider">
      <input type="range" name="channels" min="2" max="26" value="5" aria-label="Voice channels">
      <output name="channelsOut" for="channels">5</output>
    </div>
    <p class="gdc-planner-hint">The owner bot sits in the shot caller's channel, one speaker bot in each of the others.</p>
  </fieldset>
  <fieldset data-step="4">
    <legend>Do allies on another Discord server join?</legend>
    <label><input type="radio" name="allies" value="no" checked> No</label>
    <label><input type="radio" name="allies" value="yes"> Yes</label>
  </fieldset>
  <fieldset data-step="5">
    <legend>Which bot do you use?</legend>
    <label><input type="radio" name="host" value="hosted" checked> The free hosted bot</label>
    <label><input type="radio" name="host" value="self"> My own, self-hosted</label>
  </fieldset>
  <div data-step="6" id="gdc-planner-steps" class="gdc-planner-steps" aria-live="polite"></div>
  <div class="gdc-planner-nav" hidden>
    <button type="button" class="md-button" data-nav="prev">← Previous</button>
    <button type="button" class="md-button md-button--primary" data-nav="next">Next →</button>
    <a class="md-button md-button--primary" data-nav="add" href="https://discord.com/discovery/applications/1484911601210495038" target="_blank" rel="noopener" hidden>Add the bot to Discord</a>
  </div>
</form>

<noscript>The planner needs JavaScript. The same steps, without the planner: <a href="../get-started/#set-up">Set up in your server</a>.</noscript>

The steps follow [Set up in your server](get-started.md#set-up); [caller modes](get-started.md#caller-modes) shows who hears whom in each mode.
