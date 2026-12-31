"""Show "N min read" under the title of the Use the bot pages."""

import math
import re

PAGES = {"get-started.md", "modes.md", "setup-planner.md", "permissions.md", "private-channels.md", "troubleshooting.md"}
WORDS_PER_MINUTE = 200


def on_page_content(html, page, **kwargs):
    if page.file.src_uri not in PAGES:
        return html
    text = re.sub(r"<pre.*?</pre>|<[^>]+>", " ", html, flags=re.S)
    minutes = max(1, math.ceil(len(re.findall(r"\w+", text)) / WORDS_PER_MINUTE))
    note = '<p class="gdc-reading-time">%d min read</p>' % minutes
    return re.sub(r"(</h1>)", r"\1" + note, html, count=1)
