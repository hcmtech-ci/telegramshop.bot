"""Shared HTML shell for the Admin Web App."""

import base64
from contextlib import contextmanager
from contextvars import ContextVar
import hashlib
from html import escape

from aiohttp import web

from app.database.branding import DEFAULT_NAMES
from app.admin_forms import csrf_input
from app.services.permissions import allows


STYLE = """
:root { color-scheme:light; --ink:#1b2737; --muted:#526278; --paper:#f2f5f8; --line:#d9e3ec; --teal:#086b61;
        --surface:#fff; --tile:#edf4f7; --field-border:#9eb0c1; --link:#095b66; }
:root[data-theme=dark] {
  color-scheme:dark; --ink:#e8eff8; --muted:#afbed1; --paper:#101823; --line:#354457; --teal:#13796c;
  --surface:#1c2736; --tile:#243447; --field-border:#64778e; --link:#8ae0cf;
}
* { box-sizing:border-box; }
body { margin:0; font:1rem/1.65 "Noto Sans Myanmar","Myanmar Text","Myanmar Sangam MN",system-ui,sans-serif;
       color:var(--ink); background:var(--paper); overflow-wrap:anywhere; }
.shell { display:grid; grid-template-columns:13rem minmax(0,1fr); min-height:100vh; }
aside { background:#122539; color:#e8f2fc; padding:.55rem .6rem; }
.sidebar { position:sticky; top:.5rem; }
.brand { display:flex; align-items:center; gap:.4rem; padding:.3rem .35rem .55rem; color:white; font-weight:750; }
.brand-mark { display:grid; place-items:center; flex:0 0 1.65rem; height:1.65rem; border-radius:.5rem; background:#197769; color:white; }
.menu { display:grid; gap:.12rem; }
.menu a { color:#cfdfed; text-decoration:none; padding:.4rem .65rem; border-radius:.55rem; min-height:44px;
          display:flex; align-items:center; }
.menu a:hover, .menu a[aria-current] { background:#24435a; color:white; }
.menu a[aria-current] { box-shadow: inset .18rem 0 #76dec4; }
.menu-divider { border-top:1px solid #3a5060; margin-top:.5rem; padding-top:.5rem; }
.identity { margin-top:.55rem; border-top:1px solid #3a5060; padding:.45rem .35rem 0; }
.identity p { margin:0 0 .3rem; color:#bfd3e3; font-size:.85rem; }
.identity button { background:#263f57; border-color:#395971; color:white; }
.mobile-menu { display:none; }
main { width:min(100%,72rem); min-width:0; padding:clamp(.65rem,1.6vw,1.35rem); margin:0 auto; }
.public { width:min(100%,29rem); margin:clamp(.75rem,6vh,4rem) auto; }
.public .brand { color:var(--ink); }
h1,h2,h3 { line-height:1.55; margin:0 0 .3rem; }
h1 { font-size:clamp(1.18rem,2.3vw,1.75rem); }
h2 { font-size:1.2rem; } h3 { font-size:1rem; }
p { margin:.2rem 0 .55rem; } a { color:var(--link); text-underline-offset:.18em; }
.page-bar { display:flex; align-items:center; justify-content:space-between; gap:.4rem; margin-bottom:.3rem; }
.page-bar h1 { min-width:0; margin:0; }
.theme-control { display:block; flex-shrink:0; }
.theme-control select { min-height:44px; font-size:.85rem; padding:.15rem .35rem; }
.visually-hidden { position:absolute; width:1px; height:1px; padding:0; margin:-1px; overflow:hidden;
                   clip-path:inset(50%); white-space:nowrap; border:0; }
.lede { color:var(--muted); margin-bottom:.55rem; }
.actions, .pager { display:flex; flex-wrap:wrap; align-items:center; gap:.6rem; }
.grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,19rem),1fr)); gap:.65rem; }
.card, .notice { min-width:0; padding:clamp(.65rem,1.4vw,.95rem); margin-block:.45rem; border:1px solid var(--line);
                 border-radius:.7rem; background:var(--surface); box-shadow:0 .2rem .65rem #12253908; }
.grid > .card { margin:0; }
.record-grid { align-items:start; }
.record-card { display:grid; gap:.35rem; }
.record-card h2,.record-card h3,.record-card p { margin:0; }
.record-bar { justify-content:space-between; margin-bottom:.6rem; }
.control { display:inline-flex; align-items:center; min-height:44px; padding:.25rem .65rem;
           border:1px solid var(--field-border); border-radius:.5rem; background:var(--surface);
           text-decoration:none; font-weight:650; }
.control.primary { background:var(--teal); }
.record-menu { min-width:0; }
.record-menu summary { color:var(--link); padding-inline:.35rem; }
.record-menu[open] > .menu-content { display:grid; justify-items:start; gap:.35rem;
                                    padding:.4rem; background:var(--tile); border-radius:.5rem; }
.editor { max-width:43rem; }
.editor > .actions { margin-bottom:.35rem; }
.inbound-cards { display:none; }
.queue-row { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:.15rem .55rem; }
.queue-row > a { display:inline-flex; align-items:center; min-height:44px; }
.template-preview { white-space:pre-line; color:var(--muted); font-size:.88rem; }
.record-description { display:-webkit-box; -webkit-box-orient:vertical; -webkit-line-clamp:2; overflow:hidden; }
.notice { border-left:.25rem solid var(--teal); }
.notice.error, [role=alert] { color:#912b33; }
.notice.error { border-left-color:#ba414c; background:#fff4f4; }
.fields, .card form:not(.actions) { display:grid; gap:.45rem; max-width:43rem; }
label { display:grid; gap:.25rem; font-weight:650; min-width:0; }
.fields .check { display:block; }
input,textarea,button,select { font:inherit; color:inherit; }
input:not([type=checkbox]),textarea,select { max-width:100%; min-width:0; min-height:44px; padding:.28rem .48rem;
      border:1px solid var(--field-border); border-radius:.45rem; background:var(--surface); }
input:not([type=checkbox]),textarea { width:100%; }
textarea { resize:vertical; } select { padding-right:1.4rem; }
button,summary { cursor:pointer; }
button { padding:.25rem .65rem; min-height:44px; border:1px solid var(--field-border); border-radius:.5rem;
         background:var(--surface); font-weight:650; }
button:hover { border-color:var(--teal); }
summary { padding:.45rem .2rem; min-height:44px; }
.primary { background:var(--teal); border-color:var(--teal); color:white; }
.danger { color:#912b33; border-color:#d3a1a5; }
.filter { align-items:end; margin-block:0 .6rem; max-width:44rem; } .filter label { flex:1 1 12rem; }
dl { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:.35rem .8rem; margin:.5rem 0 1rem; }
dt { color:var(--muted); } dd { margin:0; font-variant-numeric:tabular-nums; font-weight:700; }
.metrics { display:grid; grid-template-columns:repeat(auto-fit,minmax(7rem,1fr)); gap:.35rem; margin:.4rem 0; }
.metrics > div { background:var(--tile); border-radius:.55rem; padding:.35rem .48rem; min-width:0; }
.metrics dt { font-size:.82rem; }
.chip { display:inline-block; background:#e6f4ef; color:#176150; padding:.12rem .55rem; border-radius:.5rem; font-size:.83rem; }
.chip.off { background:#edf0f3; color:#506177; }
.table-scroll { max-width:100%; min-width:0; overflow:auto; }
table { width:100%; table-layout:fixed; border-collapse:collapse; text-align:left; }
th,td { padding:.35rem .42rem; border-bottom:1px solid var(--line); overflow-wrap:anywhere; }
th { background:var(--tile); font-size:.83rem; }
.records { list-style:none; padding:0; margin:0; }
.records > li { padding:.5rem .65rem; background:var(--surface); border:1px solid var(--line); border-radius:.65rem; margin-bottom:.4rem; }
.message-body { white-space: pre-wrap; overflow-wrap: anywhere; }
.qr { display: block; max-width: 10rem; width: 100%; height: auto; }
:focus-visible { outline:3px solid #27819c; outline-offset:2px; }
:root[data-theme=dark] .chip { background:#22413d; color:#a7ead8; }
:root[data-theme=dark] .chip.off { background:var(--tile); color:var(--muted); }
:root[data-theme=dark] .notice.error { background:#452b36; }
:root[data-theme=dark] .danger, :root[data-theme=dark] .notice.error, :root[data-theme=dark] [role=alert] { color:#ffc3ca; }
@media(max-width:47rem) {
  .shell { display:block; }
  aside { padding:.1rem .65rem; }
  .desktop-menu { display:none; } .mobile-menu { display:block; }
  .mobile-menu summary { color:white; font-weight:750; }
  .mobile-menu[open] summary { margin-bottom:.4rem; }
  .identity { margin-top:.5rem; }
  .metrics { grid-template-columns:repeat(2,minmax(0,1fr)); }
  .inbound-table { display:none; }
  .inbound-cards { display:grid; gap:.4rem; }
  .inbound-card { padding:.45rem; border:1px solid var(--line); border-radius:.5rem; }
  .inbound-card dl { margin:0; }
}
"""
STYLE_HASH = base64.b64encode(hashlib.sha256(STYLE.encode("utf-8")).digest()).decode("ascii")
THEME_SCRIPT = """
(() => {
  const media = matchMedia("(prefers-color-scheme: dark)");
  let choice = "auto";
  try {
    const saved = localStorage.getItem("telegramshop.admin.theme");
    if (saved === "dark" || saved === "light") choice = saved;
  } catch {}
  const apply = () => { document.documentElement.dataset.theme = choice === "auto"
    ? (media.matches ? "dark" : "light") : choice; };
  apply();
  media.addEventListener?.("change", apply);
  document.addEventListener("DOMContentLoaded", () => {
    const control = document.querySelector("#admin-theme");
    control.value = choice;
    control.addEventListener("change", () => {
      choice = control.value;
      try { localStorage.setItem("telegramshop.admin.theme", choice); } catch {}
      apply();
    });
  });
})();
"""
THEME_HASH = base64.b64encode(hashlib.sha256(THEME_SCRIPT.encode("utf-8")).digest()).decode("ascii")
THEME_PICKER = """<label class="theme-control"><span class="visually-hidden">အရောင်ပုံစံ</span>
<select id="admin-theme"><option value="auto">စနစ်အတိုင်း</option>
<option value="light">အဖြူ</option><option value="dark">အနက်</option></select></label>"""


ADMIN_CONTEXT = ContextVar("admin_page_context", default=None)
NAVIGATION = (
    ("/", "ခြုံငုံသုံးသပ်ချက်"), ("/panels", "Panel များ"), ("/overview", "Inbound များ"),
    ("/kbzpay", "KBZPay"), ("/plans", "ပလန်များ"), ("/renewals", "Key သက်တမ်းတိုးမှု"),
    ("/customers", "ဖောက်သည်များ"), ("/support", "အကူအညီ Inbox"), ("/message-templates", "စာတိုပုံစံများ"),
)
OWNER_NAVIGATION = (("/branding", "အမှတ်တံဆိပ်"), ("/accounts", "Admin အကောင့်များ"), ("/restore", "ဒေတာ ပြန်ယူရန်"))


@contextmanager
def admin_page_context(request, admin_name):
    token = ADMIN_CONTEXT.set((request.path, request.get("account"), admin_name, csrf_input(request) if request.get("token") else ""))
    try:
        yield
    finally:
        ADMIN_CONTEXT.reset(token)


def brand_header(name):
    return f'<div class="brand"><span class="brand-mark" aria-hidden="true">✦</span>{escape(name)}</div>'


def sidebar(path, account, name, csrf):
    def links(entries):
        items = []
        for url, label in entries:
            active = path == url or (url != "/" and path.startswith(f"{url}/"))
            current = ' aria-current="page"' if active else ""
            items.append(f'<a href="{url}"{current}>{label}</a>')
        return "".join(items)

    permission = {"/panels": "panels", "/overview": "panels", "/kbzpay": "kbzpay", "/plans": "plans",
                  "/renewals": "renewals", "/support": "support", "/customers": "customers",
                  "/message-templates": "templates"}
    restricted = account["totp_required"] and not account["has_totp"]
    entries = tuple((url, label) for url, label in NAVIGATION
                    if not restricted and (url not in permission or allows(account, permission[url])))
    if not restricted and allows(account, "manual_keys") and not allows(account, "customers"):
        entries += (("/customers/issue", "Key ထုတ်ပေးရန်"),)
    entries += (("/security", "လုံခြုံရေး"),)
    if not restricted:
        entries += (("/sessions", "ဝင်ထားသော စက်များ"),)
    owner_links = f'<div class="menu menu-divider">{links(OWNER_NAVIGATION)}</div>' if allows(account, "owner") else ""
    menu = f"""<nav aria-label="စီမံခန့်ခွဲမှု">
<div class="menu">{links(entries)}</div>{owner_links}</nav>
<div class="identity"><p>{escape(account["username"])} · {escape(account["role"].title())}</p>
<form action="/logout" method="post">{csrf}<button>ထွက်ရန်</button></form></div>"""
    return f"""<aside><div class="sidebar">
<div class="desktop-menu">{brand_header(name)}{menu}</div>
<details class="mobile-menu"><summary>{escape(name)} · မီနူး</summary>{menu}</details>
</div></aside>"""


def page(title, body, status=200):
    path, account, name, csrf = ADMIN_CONTEXT.get() or ("", None, DEFAULT_NAMES["admin_name"], "")
    header = brand_header(name) if account is None else ""
    main = (f'<main{" class=public" if account is None else ""}>{header}'
            f'<header class="page-bar"><h1>{escape(title)}</h1>{THEME_PICKER}</header>{body}</main>')
    layout = f'<div class="shell">{sidebar(path, account, name, csrf)}{main}</div>' if account is not None else main
    return web.Response(
        text=f"""<!doctype html>
<html lang="my"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{escape(title)} · {escape(name)}</title><style>{STYLE}</style><script>{THEME_SCRIPT}</script></head>
<body>{layout}</body></html>""",
        content_type="text/html", status=status,
    )

def edit_page(title, form, back, message="", status=200):
    notice = (f'<p class="notice{" error" if status >= 400 else ""}" role="status">{escape(message)}</p>'
              if message else "")
    return page(title, f"""<section class="card editor">{notice}
<div class="actions"><a class="control" href="{back}">မသိမ်းဘဲ ပြန်ရန်</a></div>
{form}</section>""", status)


def record_menu(content):
    return f'<details class="record-menu"><summary>နောက်ထပ်</summary><div class="menu-content">{content}</div></details>'


def remove_confirmation(action, csrf, message):
    return f"""<details><summary class="danger">ဖယ်ရှားရန်</summary><p>{escape(message)}</p>
<form method="post" action="{action}">{csrf}
<button class="danger">ဖယ်ရှားမှု အတည်ပြုရန်</button></form></details>"""
