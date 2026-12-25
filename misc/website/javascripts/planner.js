// Setup planner (setup-planner.md): turns the answers into setup steps.
(function () {
  var HOSTED_SPEAKERS = 10;
  var DISCOVERY = "https://discord.com/discovery/applications/1484911601210495038";
  var GITHUB = "https://github.com/sealbro/go-discord-caller";

  var MODES = {
    one: {
      name: "One shot caller",
      callers: "your shot callers",
      raid: "the shot caller joins the owner bot's channel. Run",
    },
    many: {
      name: "Squad callers",
      callers: "everyone who should be heard, usually one or two per channel",
      raid: "callers stay in their own channels. Run",
    },
    one_many: {
      name: "Lead and squads",
      callers: "the leader and one squad lead per channel",
      raid: "the leader joins the owner bot's channel, squad leads stay in their channels. Run",
    },
  };

  function el(tag, html) {
    var node = document.createElement(tag);
    node.innerHTML = html;
    return node;
  }

  function render(form, out) {
    var mode = MODES[form.elements.mode.value] || MODES.one;
    var channels = Math.min(26, Math.max(2, parseInt(form.elements.channels.value, 10) || 2));
    var n = channels - 1; // speaker bots: the owner bot covers the shot caller's channel
    var allies = form.elements.allies.value === "yes";
    var hosted = form.elements.host.value === "hosted";
    var bots = n === 1 ? "1 speaker bot" : n + " speaker bots";
    var priority = form.elements.talk.value === "priority";

    var steps = [];
    if (hosted) {
      steps.push('Add the <a href="' + DISCOVERY + '">hosted bot</a> to your server.');
    } else {
      steps.push(
        "Create one owner bot and " + bots + " in the Discord Developer Portal and run " +
          'go-discord-caller with their tokens (<a href="../self-host/">Self-host</a>). Invite the owner bot with the link it logs at startup.'
      );
    }
    steps.push(
      "Create a role in Server Settings → Roles, for example <strong>Caller</strong>. It needs " +
        (priority ? "only the <strong>Priority Speaker</strong> permission" : "<strong>no permissions</strong>") +
        ". Give it to " + mode.callers + ", not the whole raid: " +
        "everyone with it is relayed, open microphones included."
    );
    steps.push(
      "Run <code>/setup</code>. Its wizard asks for that role, the shot caller's voice channel and the " +
        "first speaker bot" +
        ": press <strong>Invite to Server</strong>, and once the bot joins, pick its channel."
    );
    if (n > 1) {
      steps.push(
        "Add the other speakers in <code>/setup</code> → <strong>Add Speaker</strong>, then give each its channel in " +
          "<strong>Bind Speakers</strong>, until you have " + bots + ", one for each channel besides the shot caller's."
      );
    }
    if (priority) {
      steps.push(
        "Each caller adds two keybinds in Discord's <strong>desktop app</strong>, User Settings → Keybinds: " +
          "<strong>Push to Talk (Priority)</strong> (hold while speaking) and <strong>Voice Activity Priority</strong> " +
          "(press, then speak). Neither exists on a phone or in a browser. " +
          'More: <a href="../guides/teamspeak-alternative/#whisper-style-calls-with-priority-mode">priority mode</a>.'
      );
    }
    if (mode !== MODES.one || priority) {
      var defaults = [];
      if (mode !== MODES.one) {
        defaults.push("pick <strong>" + mode.name + "</strong> in <strong>Default mode for /start</strong>");
      }
      if (priority) {
        defaults.push("turn on <strong>Priority by default</strong>");
      }
      steps.push(
        "In <code>/setup</code>, " + defaults.join(" and ") + ", so every <code>/start</code> uses " +
          (defaults.length > 1 ? "them" : "it") + "."
      );
    }
    steps.push(
      "Raid night: " + mode.raid + " <code>/start</code>. <code>/stop</code> ends the raid." +
        (priority ? " The button in <code>/status</code> turns priority mode on or off during a raid." : "")
    );
    if (allies) {
      steps.push(
        "Allies: share the relay code from the start reply or <code>/status</code>. They do the same steps in " +
          "their own server and run <code>/start code:</code> with your code. " +
          (mode === MODES.one
            ? "In One shot caller mode they listen only."
            : "If they pick the same mode as you, their callers are heard back.")
      );
    }

    out.textContent = "";
    out.appendChild(el("p", "<strong>You need:</strong> " + channels + " channels: 1 owner bot and " + bots + ", mode <strong>" + mode.name + "</strong>" +
      (priority ? ", priority mode" : "") + "."));
    if (hosted && n > HOSTED_SPEAKERS) {
      out.appendChild(
        el(
          "p",
          "⚠️ The hosted bot covers " + (HOSTED_SPEAKERS + 1) + " channels: the owner bot and " + HOSTED_SPEAKERS +
            " speaker bots. Ask for more on " +
            '<a href="https://github.com/sealbro/go-discord-caller/issues">GitHub</a>, or self-host for as many as you want.'
        )
      );
    }
    var list = document.createElement("ol");
    steps.forEach(function (s) {
      list.appendChild(el("li", s));
    });
    out.appendChild(list);
  }

  var LAST_STEP = 6;
  var STORE_KEY = "gdc-planner";
  var STORE_TTL = 24 * 60 * 60 * 1000;

  // Answers stay in this browser for a day, so a visitor who leaves to invite
  // a bot comes back to the same plan. Storage can be blocked (private mode),
  // so every access is allowed to fail.
  function load() {
    try {
      var saved = JSON.parse(localStorage.getItem(STORE_KEY));
      if (saved && Date.now() - saved.at < STORE_TTL) return saved;
      localStorage.removeItem(STORE_KEY);
    } catch (e) {}
    return null;
  }

  // The day counts from the first answer, not the latest visit.
  function save(form, step) {
    try {
      var f = form.elements;
      var saved = load();
      localStorage.setItem(STORE_KEY, JSON.stringify({
        at: saved ? saved.at : Date.now(),
        step: step,
        mode: f.mode.value,
        talk: f.talk.value,
        channels: f.channels.value,
        allies: f.allies.value,
        host: f.host.value,
      }));
    } catch (e) {}
  }

  function restore(form, saved) {
    var f = form.elements;
    if (MODES[saved.mode]) f.mode.value = saved.mode;
    if (saved.talk === "always" || saved.talk === "priority") f.talk.value = saved.talk;
    var n = parseInt(saved.channels, 10);
    if (n >= 2 && n <= 26) f.channels.value = String(n);
    if (saved.allies === "yes" || saved.allies === "no") f.allies.value = saved.allies;
    if (saved.host === "hosted" || saved.host === "self") f.host.value = saved.host;
  }

  function init() {
    var form = document.getElementById("gdc-planner");
    var out = document.getElementById("gdc-planner-steps");
    if (!form || !out) return;
    var panes = form.querySelectorAll("[data-step]");
    var dots = form.querySelectorAll("[data-goto]");
    var nav = form.querySelector(".gdc-planner-nav");
    var prev = form.querySelector('[data-nav="prev"]');
    var next = form.querySelector('[data-nav="next"]');
    var add = form.querySelector('[data-nav="add"]');
    var step = 1;

    function show(n) {
      step = Math.min(LAST_STEP, Math.max(1, n));
      panes.forEach(function (p) {
        p.hidden = Number(p.getAttribute("data-step")) !== step;
      });
      dots.forEach(function (d) {
        var at = Number(d.getAttribute("data-goto"));
        d.parentNode.className = at === step ? "current" : at < step ? "done" : "";
        if (at === step) d.setAttribute("aria-current", "step");
        else d.removeAttribute("aria-current");
      });
      prev.disabled = step === 1;
      next.textContent = step === LAST_STEP - 1 ? "Show my steps →" : "Next →";
      next.hidden = step === LAST_STEP;
      add.hidden = step !== LAST_STEP;
      var hosted = form.elements.host.value === "hosted";
      add.href = hosted ? DISCOVERY : GITHUB;
      add.textContent = hosted ? "Add the bot to Discord" : "Self-host it from GitHub";
      render(form, out);
      save(form, step);
    }

    // Without the script every question shows at once; with it, one at a time.
    nav.hidden = false;
    var talkHint = form.querySelector("[data-talk-hint]");
    var showChannels = function () {
      form.elements.channelsOut.value = form.elements.channels.value;
      // The desktop-app warning only matters once the second key is picked.
      talkHint.hidden = form.elements.talk.value !== "priority";
    };
    form.addEventListener("input", function () {
      showChannels();
      render(form, out);
      save(form, step);
    });
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      show(step + 1);
    });
    prev.addEventListener("click", function () {
      show(step - 1);
    });
    next.addEventListener("click", function () {
      show(step + 1);
    });
    dots.forEach(function (d) {
      d.addEventListener("click", function () {
        show(Number(d.getAttribute("data-goto")));
      });
    });
    var saved = load();
    if (saved) restore(form, saved);
    showChannels();
    show(saved ? Math.min(LAST_STEP, Math.max(1, parseInt(saved.step, 10) || 1)) : 1);
  }

  // Material's instant navigation swaps pages without a reload; document$
  // fires on every page it shows.
  if (typeof document$ !== "undefined") {
    document$.subscribe(init);
  } else {
    document.addEventListener("DOMContentLoaded", init);
  }
})();
