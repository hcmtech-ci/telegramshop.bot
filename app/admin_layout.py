"""Shared HTML shell for the Admin Web App."""

import base64
import hashlib
from html import escape

from aiohttp import web


STYLE = """
* { box-sizing: border-box; }
body { margin: 0; font: 1rem/1.5 system-ui, sans-serif; color: #18263a; background: #f1f5f9; }
main { max-width: 70rem; margin: auto; padding: clamp(1rem, 4vw, 3rem); }
h1, h2, h3 { line-height: 1.2; }
a { color: #164e9b; }
nav, .actions { display: flex; flex-wrap: wrap; align-items: center; gap: .75rem; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 22rem), 1fr)); gap: 1rem; }
.card { min-width: 0; padding: 1.25rem; margin-block: 1rem; border: 1px solid #cbd5e1;
        border-radius: .75rem; background: white; overflow-wrap: anywhere; }
.fields { display: grid; gap: .85rem; }
.fields label { display: grid; gap: .25rem; font-weight: 600; }
.fields .check { display: block; }
input, textarea, button { font: inherit; color: inherit; }
input:not([type=checkbox]), textarea { width: 100%; min-width: 0; padding: .55rem;
                                      border: 1px solid #64748b; border-radius: .35rem; }
textarea { resize: vertical; }
button { padding: .5rem .85rem; min-height: 2.75rem; border: 1px solid #64748b;
         border-radius: .35rem; background: white; cursor: pointer; }
.primary { background: #17457d; border-color: #17457d; color: white; }
.danger { color: #991b1b; }
.message-body { white-space: pre-wrap; overflow-wrap: anywhere; }
.qr { display: block; max-width: 10rem; width: 100%; height: auto; }
:focus-visible { outline: 3px solid #2563eb; outline-offset: 2px; }
"""
STYLE_HASH = base64.b64encode(hashlib.sha256(STYLE.encode("utf-8")).digest()).decode("ascii")


def page(title, body, status=200):
    return web.Response(
        text=f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{escape(title)}</title><style>{STYLE}</style></head>
<body><main><h1>{escape(title)}</h1>{body}</main></body></html>""",
        content_type="text/html", status=status,
    )
