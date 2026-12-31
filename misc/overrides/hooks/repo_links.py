"""Embed docs/ files into their site pages with links that work on the site.

Those files link relative to docs/ for readers on GitHub. The hook pulls the
file in before mkdocs checks links: a doc with its own page links there, so
mkdocs still validates it, and any other repo file links to GitHub.
"""

import os
import posixpath
import re

REPO = "https://github.com/sealbro/go-discord-caller/blob/main/"
SITE_PAGES = {
    "docs/VOICE_FLOW.md": "voice-flow.md",
    "docs/METRICS.md": "metrics.md",
    "docs/LATENCY.md": "latency.md",
    "docs/PERMISSIONS.md": "permissions.md",
    "docs/CONFIGURATION.md": "configuration.md",
}
EMBED = re.compile(r'^--8<-- "(docs/[^"]+)"$', re.M)
LINK = re.compile(r"\[([^\]]*)\]\((?!https?://|#|mailto:)([^)\s]+)\)")
PAGE_TITLES = {
    "voice-flow.md": "How it works",
    "metrics.md": "Metrics",
    "latency.md": "Audio latency",
    "permissions.md": "Bot permissions",
    "configuration.md": "Configuration",
}


def _site_link(match, root):
    text, target = match.group(1), match.group(2)
    target, _, anchor = target.partition("#")
    path = posixpath.normpath(posixpath.join("docs", target))
    if path.startswith("..") or not os.path.isfile(os.path.join(root, path)):
        return match.group(0)
    suffix = "#" + anchor if anchor else ""
    if path in SITE_PAGES:
        page = SITE_PAGES[path]
        if text == posixpath.basename(path):
            text = PAGE_TITLES[page]
        return "[" + text + "](" + page + suffix + ")"
    return "[" + text + "](" + REPO + path + suffix + ")"


def on_page_markdown(markdown, page, config, **kwargs):
    root = os.path.dirname(config.config_file_path)

    def embed(match):
        with open(os.path.join(root, match.group(1)), encoding="utf-8") as f:
            return LINK.sub(lambda m: _site_link(m, root), f.read())

    return EMBED.sub(embed, markdown)
