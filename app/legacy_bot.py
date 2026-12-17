# ================= TELEGRAM BOT =================

from app.integrations.xui.client import XUIError, XUIPanel, _dict, _obj, _string_list

import asyncio, logging, sqlite3, json, html, os, re, time
from secrets import token_urlsafe
from collections import defaultdict, deque
from datetime import datetime, timezone, timedelta
from dateutil.relativedelta import relativedelta
from cryptography.fernet import Fernet, InvalidToken
from aiogram import Bot, Dispatcher, F, BaseMiddleware, types as telegram_types
from aiogram.filters import CommandStart, Command, CommandObject
from aiogram.types import Message, CallbackQuery, InlineKeyboardMarkup, InlineKeyboardButton, BufferedInputFile, WebAppInfo
from aiogram.fsm.context import FSMContext
from aiogram.fsm.state import State, StatesGroup
from aiogram.fsm.storage.memory import MemoryStorage
from app.config.settings import TOKEN, DB_PATH, FERNET_KEY
from app.config.mini_app import mini_app_config
from app.database import customer_shop as shop
from app.database.branding import defaults as seed_branding, display_names
from app.database import manual_keys
from app.services import key_provisioning, key_usage
from app.database import renewals as renewal_store
from app.database import support as support_store
from app.database.admin_accounts import separate_admin_path, telegram_admin, telegram_admin_ids
from app.services.permissions import allows
from app.database.backup_runtime import live_data_lock
from app.database.monitoring import migrate_monitoring
from app.database.panels import migrate_panel_audit
from app.database.shop_settings import migrate_shop_settings
from app.services import renewals as renewal_service
from app.services import support as support_service
from app.services.message_templates import detailed_message, message, migrate_templates
from app.services.shop_order_notice import money, notify_order, order_payment, plan_terms
fernet=Fernet(FERNET_KEY.encode())
logging.basicConfig(level=logging.INFO,format='%(asctime)s %(levelname)s %(message)s'); log=logging.getLogger('shopbot')
bot=Bot(TOKEN); dp=Dispatcher(storage=MemoryStorage())
LEGACY_REGIONS = frozenset({"jp", "sg"})
MIN_TOPUP = 1000


class Flow(StatesGroup):
    confirm_plan=State(); topup_amount=State(); topup_proof=State(); admin_amount=State()
    renewal_plan=State(); renewal_confirm=State()
    panel_name=State(); panel_url=State(); panel_user=State(); panel_pass=State(); panel_host=State()
    free_plan=State(); free_days=State()

def db():
    c=sqlite3.connect(DB_PATH,timeout=30); c.row_factory=sqlite3.Row; c.execute('PRAGMA foreign_keys=ON'); return c
def now(): return datetime.now(timezone.utc).isoformat()
def admin(uid, permission="admin", *, web_for_totp=False):
    actor = telegram_admin(uid)
    return allows(actor, permission) and not (web_for_totp and actor["has_totp"])


def admin_recipients(permission="admin"):
    for uid in telegram_admin_ids():
        if admin(uid, permission):
            yield uid
def touch(uid,name,username=None,first_name=None,last_name=None):
    with db() as c: c.execute('''INSERT INTO users(id,name,created,username,first_name,last_name) VALUES(?,?,?,?,?,?)
        ON CONFLICT(id) DO UPDATE SET name=excluded.name,username=COALESCE(excluded.username,users.username),
        first_name=COALESCE(excluded.first_name,users.first_name),last_name=COALESCE(excluded.last_name,users.last_name)''',
        (uid,name,now(),username,first_name,last_name))
def balance(uid):
    with db() as c:
        r=c.execute('SELECT balance FROM users WHERE id=?',(uid,)).fetchone(); return r['balance'] if r else 0
def setting(key,default=''):
    with db() as c:
        r=c.execute('SELECT value FROM settings WHERE key=?',(key,)).fetchone()
        return r['value'] if r else default
def set_setting(key,value):
    with db() as c: c.execute('INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value',(key,str(value)))
def maintenance_active(): return setting('maintenance_mode','0')=='1'
def active_pause(uid):
    with db() as c: r=c.execute('SELECT blocked_until FROM users WHERE id=?',(uid,)).fetchone()
    if not r or not r['blocked_until']: return None
    try: until=datetime.fromisoformat(r['blocked_until'])
    except ValueError: until=None
    if until and until>datetime.now(timezone.utc): return until
    with db() as c: c.execute('UPDATE users SET blocked_until=NULL WHERE id=?',(uid,))
    return None
def pause_customer(uid,minutes,name='Customer'):
    until=datetime.now(timezone.utc)+timedelta(minutes=minutes)
    with db() as c:
        c.execute('''INSERT INTO users(id,name,created,blocked_until) VALUES(?,?,?,?)
            ON CONFLICT(id) DO UPDATE SET blocked_until=excluded.blocked_until''',(uid,name,now(),until.isoformat(timespec='seconds')))
    return until
def resume_customer(uid):
    with db() as c: return c.execute('UPDATE users SET blocked_until=NULL WHERE id=?',(uid,)).rowcount>0
def init_db():
    separate_admin_path()
    with db() as c:
        c.executescript('''PRAGMA journal_mode=WAL;
        CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY,name TEXT,balance INTEGER NOT NULL DEFAULT 0,created TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS topups(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,amount INTEGER,proof_file TEXT,status TEXT DEFAULT 'pending',created TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS orders(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,plan TEXT,months INTEGER,devices INTEGER,amount INTEGER,status TEXT DEFAULT 'awaiting_admin',panel_id INTEGER,inbound_id INTEGER,client_info TEXT,created TEXT NOT NULL,key_enabled INTEGER NOT NULL DEFAULT 1,waiting_notified INTEGER NOT NULL DEFAULT 0,deleted_at TEXT,connection_notified INTEGER NOT NULL DEFAULT 1,first_connected_at TEXT,expiry_reminder_sent INTEGER NOT NULL DEFAULT 0,expiry_reminder_at TEXT);
        CREATE TABLE IF NOT EXISTS panels(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT,base_url TEXT,username TEXT,password_enc TEXT,share_host TEXT,enabled INTEGER DEFAULT 1,created TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS ledger(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,delta INTEGER,note TEXT,admin_id INTEGER,created TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS free_keys(id INTEGER PRIMARY KEY AUTOINCREMENT,admin_id INTEGER,user_id INTEGER,plan TEXT,months INTEGER,devices INTEGER,panel_id INTEGER,inbound_id INTEGER,client_info TEXT,created TEXT NOT NULL,duration_days INTEGER,key_enabled INTEGER NOT NULL DEFAULT 1,deleted_at TEXT,connection_notified INTEGER NOT NULL DEFAULT 1,first_connected_at TEXT,expiry_reminder_sent INTEGER NOT NULL DEFAULT 0,expiry_reminder_at TEXT);
        CREATE TABLE IF NOT EXISTS redeem_codes(code TEXT PRIMARY KEY,admin_id INTEGER NOT NULL,free_key_id INTEGER NOT NULL UNIQUE,batch_id TEXT,created TEXT NOT NULL,used_by INTEGER,used_at TEXT);
        CREATE TABLE IF NOT EXISTS connection_events(id INTEGER PRIMARY KEY AUTOINCREMENT,key_type TEXT NOT NULL,key_id INTEGER NOT NULL,customer_id INTEGER,customer_name TEXT,username TEXT,issuer_admin_id INTEGER,plan TEXT,panel_name TEXT,inbound TEXT,client_email TEXT,client_app TEXT,hwid_count INTEGER,hwid_limit INTEGER,event_type TEXT NOT NULL DEFAULT 'first_connection',connected_at TEXT NOT NULL);
        CREATE INDEX IF NOT EXISTS idx_connection_events_connected_at ON connection_events(id DESC);
        ''')
        redeem_cols={r['name'] for r in c.execute('PRAGMA table_info(redeem_codes)').fetchall()}
        if 'batch_id' not in redeem_cols: c.execute('ALTER TABLE redeem_codes ADD COLUMN batch_id TEXT')
        event_cols={r['name'] for r in c.execute('PRAGMA table_info(connection_events)').fetchall()}
        if 'hwid_count' not in event_cols: c.execute('ALTER TABLE connection_events ADD COLUMN hwid_count INTEGER')
        if 'hwid_limit' not in event_cols: c.execute('ALTER TABLE connection_events ADD COLUMN hwid_limit INTEGER')
        order_cols={r['name'] for r in c.execute('PRAGMA table_info(orders)').fetchall()}
        if 'key_enabled' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN key_enabled INTEGER NOT NULL DEFAULT 1')
        if 'waiting_notified' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN waiting_notified INTEGER NOT NULL DEFAULT 0')
        if 'deleted_at' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN deleted_at TEXT')
        if 'connection_notified' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN connection_notified INTEGER NOT NULL DEFAULT 1')
        if 'first_connected_at' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN first_connected_at TEXT')
        if 'expiry_reminder_sent' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN expiry_reminder_sent INTEGER NOT NULL DEFAULT 0')
        if 'expiry_reminder_at' not in order_cols: c.execute('ALTER TABLE orders ADD COLUMN expiry_reminder_at TEXT')
        free_cols={r['name'] for r in c.execute('PRAGMA table_info(free_keys)').fetchall()}
        if 'duration_days' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN duration_days INTEGER')
        if 'key_enabled' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN key_enabled INTEGER NOT NULL DEFAULT 1')
        if 'deleted_at' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN deleted_at TEXT')
        if 'connection_notified' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN connection_notified INTEGER NOT NULL DEFAULT 1')
        if 'first_connected_at' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN first_connected_at TEXT')
        if 'expiry_reminder_sent' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN expiry_reminder_sent INTEGER NOT NULL DEFAULT 0')
        if 'expiry_reminder_at' not in free_cols: c.execute('ALTER TABLE free_keys ADD COLUMN expiry_reminder_at TEXT')
        user_cols={r['name'] for r in c.execute('PRAGMA table_info(users)').fetchall()}
        for col in ('username','first_name','last_name','blocked_until'):
            if col not in user_cols: c.execute(f'ALTER TABLE users ADD COLUMN {col} TEXT')
        panel_cols={r['name'] for r in c.execute('PRAGMA table_info(panels)').fetchall()}
        if 'share_host' not in panel_cols: c.execute('ALTER TABLE panels ADD COLUMN share_host TEXT')
        if 'created' not in panel_cols: c.execute("ALTER TABLE panels ADD COLUMN created TEXT NOT NULL DEFAULT ''")

        migrate_shop_settings(c)
        shop.migrate_customer_shop(c)
        manual_keys.migrate(c)
        migrate_panel_audit(c)
        migrate_monitoring(c)
        renewal_store.migrate_renewals(c)
        support_store.migrate_support(c)
        migrate_templates(c)
        seed_branding(c)

RECENT_CUSTOMER_MESSAGES=defaultdict(deque)
LAST_GATE_NOTICE={}
def gate_notice_allowed(uid):
    stamp=time.monotonic()
    if stamp-LAST_GATE_NOTICE.get(uid,0)<30: return False
    LAST_GATE_NOTICE[uid]=stamp
    return True

class CustomerAccessGate(BaseMiddleware):
    async def __call__(self,handler,event,data):
        user=getattr(event,'from_user',None)
        if not user or admin(user.id): return await handler(event,data)
        reason=None
        until=active_pause(user.id)
        if maintenance_active():
            reason = message("maintenance_active")
        elif until:
            reason = message("customer_paused", timestamp=until.strftime("%Y-%m-%d %H:%M UTC"))
        if reason:
            show=gate_notice_allowed(user.id)
            if isinstance(event,CallbackQuery): await event.answer(reason if show else '',show_alert=show)
            elif isinstance(event,Message) and show: await event.answer(reason)
            return None
        if isinstance(event,Message):
            stamp=time.monotonic(); window=RECENT_CUSTOMER_MESSAGES[user.id]
            while window and stamp-window[0]>15: window.popleft()
            window.append(stamp)
            if len(window)>=9:
                until=pause_customer(user.id,1,user.full_name or 'Customer'); window.clear(); LAST_GATE_NOTICE[user.id]=stamp
                await event.answer(message("customer_spam_pause", timestamp=until.strftime("%H:%M UTC")))
                for aid in admin_recipients("customers"):
                    try: await bot.send_message(aid, message("admin_spam_pause", customer_name=user.full_name, customer_id=user.id))
                    except Exception: pass
                return None
        return await handler(event,data)

dp.message.outer_middleware(CustomerAccessGate())
dp.callback_query.outer_middleware(CustomerAccessGate())

def kb(rows): return InlineKeyboardMarkup(inline_keyboard=[[InlineKeyboardButton(text=t,callback_data=d) for t,d in row] for row in rows])


def region_name(region):
    if region in LEGACY_REGIONS:
        return message("button_region_" + region)
    return region


class BotDisplayError(XUIError):
    def __init__(self, template_key):
        super().__init__(template_key)
        self.template_key = template_key


def telegram_error(error):
    if isinstance(error, BotDisplayError):
        return message(error.template_key)
    # Upstream errors may include internal URLs, credentials, or customer info.
    return message("safe_operation_error")


def subscription_history_link(url):
    label = html.escape(message("history_subscription_label"))
    return f'{label} <code>{html.escape(url)}</code>'


def status_label(status):
    if status in {"pending", "approved", "rejected", "awaiting_admin", "provisioning", "completed", "refunded", "cancelled"}:
        return message("status_" + status)
    return status


def key_status_markup(kind,key_id,enabled):
    rows=[]
    if enabled is not None:
        target=0 if enabled else 1
        label=message("button_key_disable") if enabled else message("button_key_enable")
        rows.append([(label,f'keytoggle:{kind}:{key_id}:{target}')])
    rows.append([(message("button_key_delete"),f'keydel:{kind}:{key_id}')])
    return kb(rows)
def main_kb(uid):
    rows = [
        [(message("button_buy"), "buy"), (message("button_balance"), "balance")],
        [(message("button_topup"), "topup"), (message("button_order_history"), "myorders")],
        [(message("button_my_keys"), "my-keys"), (message("button_renew"), "renew-keys")],
        [(message("button_support"), "help")],
    ]
    if admin(uid): rows.append([(message("button_admin"),'admin')])
    return kb(rows)
async def edit(q,text,markup=None,parse_mode=None):
    try: await q.message.edit_text(text,reply_markup=markup,parse_mode=parse_mode)
    except Exception: await q.message.answer(text,reply_markup=markup,parse_mode=parse_mode)
def decrypt_panel(r):
    try: password=fernet.decrypt(r['password_enc'].encode()).decode()
    except (InvalidToken,ValueError): raise BotDisplayError("error_panel_credentials")
    return {'id':r['id'],'name':r['name'],'base_url':r['base_url'],'username':r['username'],'password':password,'share_host':r['share_host'],'enabled':r['enabled']}
def panel_rows(enabled_only=False):
    with db() as c: return c.execute('SELECT * FROM panels'+(' WHERE enabled=1' if enabled_only else '')+' ORDER BY id').fetchall()
def panel_by_id(pid):
    with db() as c: r=c.execute('SELECT * FROM panels WHERE id=?',(pid,)).fetchone()
    if not r: raise BotDisplayError("error_panel_missing")
    return decrypt_panel(r)
async def client_panel(p): return XUIPanel(p['base_url'],p['username'],p['password'],p['share_host'])
def inb_name(x):
    return message("button_inbound_summary", inbound_id=x.get("id"), inbound=x.get("remark") or x.get("protocol"),
                   protocol=x.get("protocol"), port=x.get("port"))
def inbound_picker(inbounds,action_id,panel_id):
    buttons=[]
    for x in inbounds:
        title=inb_name(x); buttons.append([(title,f"inb:{action_id}:{panel_id}:{x['id']}")])
    buttons.append([(message("button_back"),'admin')]); return kb(buttons)
async def provision(p, iid, uid, plan, months, devices, ref, is_free=False, duration_days=None, quota_bytes=None):
    try:
        async with await client_panel(p) as api:
            return await key_provisioning.provision(
                api, p, int(iid), uid, plan, months, devices, ref, is_free=is_free,
                duration_days=duration_days, quota_bytes=quota_bytes)
    except key_provisioning.InboundUnavailable:
        raise BotDisplayError("error_inbound_missing") from None


async def send_client(uid, info, ref, quota_bytes=None):
    try:
        with db() as c:
            user = c.execute("SELECT name FROM users WHERE id = ?", (uid,)).fetchone()
    except sqlite3.Error:
        user = None
    await key_provisioning.send_key(bot, uid, user["name"] if user else None, info, quota_bytes)


def log_order_client(oid,uid,pid,iid,info,status='completed'):
    with db() as c: c.execute('UPDATE orders SET panel_id=?,inbound_id=?,client_info=?,status=?,connection_notified=0,first_connected_at=NULL,expiry_reminder_sent=0,expiry_reminder_at=NULL WHERE id=?',(pid,iid,json.dumps(info,ensure_ascii=False),status,oid))

def callback_admin(q, permission="admin", *, web_for_totp=False):
    return admin(q.from_user.id, permission, web_for_totp=web_for_totp)

@dp.message(CommandStart())
async def start(m, command: CommandObject, state: FSMContext):
    touch(m.from_user.id,m.from_user.full_name,m.from_user.username,m.from_user.first_name,m.from_user.last_name)
    menu = main_kb(m.from_user.id)
    admin_origin = os.getenv("ADMIN_WEB_ORIGIN", "").strip()
    if m.chat.type == "private":
        extras = []
        try:
            mini_config = mini_app_config(admin_origin)
        except ValueError:
            mini_config = None
        if mini_config:
            extras.append([InlineKeyboardButton(text=message("button_open_shop"),
                           web_app=WebAppInfo(url=f"{mini_config.origin}/mini"))])
        if admin(m.from_user.id) and re.fullmatch(r"https://[a-z0-9.-]+(?::[0-9]+)?", admin_origin):
            extras.append([InlineKeyboardButton(text=message("button_open_admin"), url=admin_origin)])
        args = command.args or ""
        payment = re.fullmatch(r"shop_topup_([0-9]{1,19})", args)
        if payment:
            await state.clear()
            extras.insert(0, [InlineKeyboardButton(text=message("button_continue_topup"),
                               callback_data=f"catalog-payment:{payment[1]}")])
        elif args == "shop_support":
            await state.clear()
            await m.answer(message("mini_support_chat"))
        menu = InlineKeyboardMarkup(inline_keyboard=extras + menu.inline_keyboard)
    names = await asyncio.to_thread(display_names)
    welcome = message("welcome", shop_name=names["shop_name"],
                      customer_name=m.from_user.first_name or message("customer_generic"),
                      balance=money(balance(m.from_user.id)))
    await m.answer(welcome,parse_mode='HTML',reply_markup=menu)
@dp.message(Command('id'))
async def get_id(m): await m.answer(message("telegram_id", customer_id=m.from_user.id))
@dp.callback_query(F.data=='home')
async def home(q,state): await state.clear(); await q.answer(); await edit(q,message("home_balance", balance=money(balance(q.from_user.id))),main_kb(q.from_user.id))
@dp.callback_query(F.data=='balance')
async def show_balance(q):
    with db() as c: rows=c.execute('SELECT delta,note FROM ledger WHERE user_id=? ORDER BY id DESC LIMIT 5',(q.from_user.id,)).fetchall()
    history=[]
    for r in rows:
        note=str(r['note'] or '')
        if note.startswith('Order #'): reason=message("wallet_reason_purchase", reference=note.split()[1])
        elif note.startswith('Topup #'): reason=message("wallet_reason_topup", reference=note.split("#", 1)[1])
        elif note.startswith('Refund #'): reason=message("wallet_reason_refund", reference=note.split("#", 1)[1])
        elif note.startswith("Renewal #"):
            reference, _, action = note.removeprefix("Renewal #").partition(" ")
            if action == "reserved":
                reason = message("wallet_reason_renewal", reference=reference)
            elif action == "refunded":
                reason = message("wallet_reason_renewal_refund", reference=reference)
            else:
                reason = note
        elif note=='Admin adjustment': reason=message("wallet_reason_admin")
        else: reason=note or message("wallet_reason_other")
        sign=message("wallet_credit") if r['delta']>0 else message("wallet_debit")
        history.append(message("wallet_history_row", action=sign, amount=money(abs(r["delta"])), reason=reason))
    details='\n'.join(history) if history else message("wallet_history_empty")
    await q.answer(); await edit(q,message("wallet_balance", balance=money(balance(q.from_user.id)), details=details),kb([[(message("button_topup"),'topup')],[(message("button_home"),'home')]]))
def order_terms(row):
    if row['plan_id'] is not None:
        return plan_terms({'name': row['plan'], 'quota_gb': row['quota_gb'],
                           'validity_days': row['validity_days'], 'price_mmk': row['price_mmk'],
                           'device_limit': row['device_limit']}).replace('\n', ' • ')
    return message("legacy_order_terms", plan_name=region_name(row["plan"]), months=row["months"], devices=row["devices"])


def order_history_entry(row, template_key):
    status = message("key_deleted_status") if row["deleted_at"] else status_label(row["status"])
    return message(template_key, order_id=row["id"], plan=order_terms(row),
                   amount=money(row["amount"]), status=status)


@dp.callback_query((F.data.in_({'buy', 'topup'})) | F.data.regexp(r'^(buy|topup)-page:[0-9]{1,19}$'))
async def show_catalog(q, state):
    if q.message.chat.type != 'private':
        return await q.answer(message("private_chat_required"), show_alert=True)
    action, _, position = q.data.partition(':')
    kind = action.split('-', 1)[0]
    offset = min(int(position or 0), shop.MAX_SQLITE_INTEGER)
    await state.clear()
    items = shop.catalog_page(kind, offset)
    # When items were removed while paging, return to the first page.
    if not items and offset:
        offset = 0
        items = shop.catalog_page(kind, offset)
    home_row = [(message("button_home"), 'home')]
    await q.answer()
    if not items:
        return await edit(q, message("plans_unavailable" if kind == "buy" else "payment_unconfigured"), kb([home_row]))

    page_size = shop.CATALOG_PAGE_SIZE
    visible = items[:page_size]
    if kind == 'buy':
        text = message("plans_list", plans="\n\n".join(
            message("numbered_entry", number=number, details=plan_terms(plan))
            for number, plan in enumerate(visible, start=offset + 1)))
        rows = [[(message("button_numbered_plan", number=number, plan_name=item["name"][:42]), f'catalog-plan:{item["id"]}')]
                for number, item in enumerate(visible, start=offset + 1)]
    else:
        text = message("payment_account_prompt")
        rows = [[(message("button_payment_account", account_name=item["name"][:44]), f'catalog-payment:{item["id"]}')] for item in visible]
    navigation = []
    if offset:
        navigation.append((message("button_prev_page"), f'{kind}-page:{max(0, offset - page_size)}'))
    if len(items) > page_size:
        navigation.append((message("button_next"), f'{kind}-page:{offset + page_size}'))
    if navigation:
        rows.append(navigation)
    rows.append(home_row)
    await edit(q, text, kb(rows))


@dp.callback_query(F.data.regexp(r'^catalog-plan:[0-9]{1,19}$'))
async def select_catalog_plan(q, state):
    if q.message.chat.type != 'private':
        return await q.answer(message("private_chat_required"), show_alert=True)
    plan_id = int(q.data.split(':', 1)[1])
    plan = shop.plan_quote(plan_id) if 0 < plan_id <= shop.MAX_SQLITE_INTEGER else None
    if plan is None:
        return await q.answer(message("bot_select_catalog_plan"), show_alert=True)
    token = token_urlsafe(16)
    await state.clear()
    await state.update_data(plan_quote=plan, checkout_token=token)
    await state.set_state(Flow.confirm_plan)
    admin_note = "\n\n" + message("order_admin_free") if admin(q.from_user.id, "keys") else ''
    await q.answer()
    await edit(q, message("order_preview", plan=plan_terms(plan), details=admin_note), kb([
        [(message("button_confirm_purchase"), f'catalog-confirm:{token}')],
        [(message("button_plan_list"), 'buy'), (message("button_cancel"), 'shop-cancel')],
    ]))


async def notify_shop_admins(method, *args, permission="admin", **kwargs):
    for admin_id in admin_recipients(permission):
        try:
            await method(admin_id, *args, **kwargs)
        except Exception:
            log.warning('Shop notification could not be sent to Telegram admin %s', admin_id)


@dp.callback_query(F.data.startswith('catalog-confirm:'))
async def confirm_catalog_plan(q, state):
    if q.message.chat.type != 'private' or await state.get_state() != Flow.confirm_plan.state:
        return await q.answer(message("bot_confirm_catalog_plan"), show_alert=True)
    draft = await state.get_data()
    token = q.data.split(':', 1)[1]
    if token != draft.get('checkout_token'):
        return await q.answer(message("selection_expired"), show_alert=True)
    user = q.from_user
    plan = draft['plan_quote']
    admin_free = admin(user.id, "keys")
    touch(user.id, user.full_name, user.username, user.first_name, user.last_name)
    try:
        result, order_id = shop.create_order(user.id, plan, token, admin_free, now())
    except ValueError:
        result, order_id = 'changed', None
    if result == 'duplicate':
        return await q.answer(message("bot_confirm_catalog_plan_2"), show_alert=True)
    await state.clear()
    await q.answer()
    if result == 'changed':
        return await edit(q, message("bot_confirm_catalog_plan_3"),
                          kb([[(message("button_plan_list"), 'buy')]]))
    if result == 'insufficient':
        return await edit(q, message("order_insufficient", plan=plan_terms(plan), balance=money(balance(user.id))),
                          kb([[(message("button_topup"), 'topup')], [(message("button_plan_list"), 'buy')]]))
    payment = order_payment(plan, admin_free)
    await edit(q, message("order_placed", order_id=order_id, plan=plan_terms(plan),
                         payment=payment, balance=money(balance(user.id))),
               main_kb(user.id))
    await notify_order(bot, order_id, user.full_name, user.id, plan, payment)


@dp.callback_query(F.data == 'shop-cancel')
async def cancel_shop(q, state):
    await state.clear()
    await q.answer(message("bot_cancel_shop"))
    await edit(q, message("bot_cancel_shop_2"), main_kb(q.from_user.id))


@dp.callback_query(F.data.regexp(r'^catalog-payment:[0-9]{1,19}$'))
async def select_payment_account(q, state):
    if q.message.chat.type != 'private':
        return await q.answer(message("private_chat_required"), show_alert=True)
    account_id = int(q.data.split(':', 1)[1])
    account = shop.payment_quote(account_id) if 0 < account_id <= shop.MAX_SQLITE_INTEGER else None
    if account is None:
        return await q.answer(message("bot_select_payment_account"), show_alert=True)
    await state.clear()
    await state.update_data(payment_account_id=account['id'], payment_revision=shop.payment_revision(account),
                            checkout_token=token_urlsafe(16))
    await state.set_state(Flow.topup_amount)
    await q.answer()
    await edit(q, message("payment_amount_prompt", account_name=account["name"], amount=money(MIN_TOPUP)),
               kb([[(message("button_account_list"), 'topup'), (message("button_cancel"), 'shop-cancel')]]))


@dp.message(Flow.topup_amount)
async def topup_amount(m, state):
    text = (m.text or '').strip().replace(',', '')
    if not text.isdecimal() or len(text) > 18 or int(text) < MIN_TOPUP:
        return await m.answer(message("payment_minimum", amount=money(MIN_TOPUP)))
    amount = int(text)
    draft = await state.get_data()
    account_id = draft.get('payment_account_id')
    account = shop.payment_quote(account_id) if account_id is not None else None
    if account is None or shop.payment_revision(account) != draft.get('payment_revision'):
        await state.clear()
        return await m.answer(message("payment_changed"), reply_markup=kb([[(message("button_account_list"), 'topup')]]))
    await state.update_data(amount=amount)
    await state.set_state(Flow.topup_proof)
    if account['qr_png']:
        await m.answer_photo(BufferedInputFile(account['qr_png'], filename='kbzpay.png'),
                             caption=message("payment_qr_caption", account_name=account["name"]))
    await m.answer(message("payment_instructions", account_name=account["name"], account_number=account["account_number"],
                           amount=money(amount), instructions=account["instructions"]),
                   reply_markup=kb([[(message("button_cancel"), 'shop-cancel')]]))


def topup_controls(topup_id):
    return kb([[(message("button_approve"), f'topupok:{topup_id}'), (message("button_reject"), f'topupno:{topup_id}')]])


def payment_snapshot(row):
    if row['payment_account_id'] is None:
        return ''
    return "\n" + message("payment_account_snapshot", account_id=row["payment_account_id"],
                          account_name=row["payment_account_name"], account_number=row["payment_account_number"])


@dp.message(Flow.topup_proof)
async def topup_proof(m, state):
    if not m.photo:
        return await m.answer(message("bot_topup_proof"))
    draft = await state.get_data()
    if not all(key in draft for key in ('payment_account_id', 'payment_revision', 'checkout_token', 'amount')):
        return
    user = m.from_user
    touch(user.id, user.full_name, user.username, user.first_name, user.last_name)
    proof = m.photo[-1].file_id
    result, topup_id, account = shop.create_topup(
        user.id, draft['payment_account_id'], draft['payment_revision'], draft['checkout_token'],
        draft['amount'], proof, now())
    if result == 'duplicate':
        return
    await state.clear()
    if result == 'changed':
        return await m.answer(message("payment_changed"), reply_markup=kb([[(message("button_account_list"), 'topup')]]))
    await m.answer(message("topup_received", topup_id=topup_id))
    await notify_shop_admins(bot.send_photo, photo=proof,
        caption=message("admin_topup", topup_id=topup_id, customer_name=user.full_name,
                        username=user.username or "-", customer_id=user.id, amount=money(draft["amount"]),
                        account_id=account["id"], account_name=account["name"], account_number=account["account_number"]),
        reply_markup=topup_controls(topup_id), permission="payments")


@dp.callback_query(F.data.regexp(r'^topup(ok|no):[0-9]{1,19}$'))
async def resolve_topup(q):
    if not callback_admin(q, "payments"):
        return await q.answer(message("permission_denied"), show_alert=True)
    action, raw_id = q.data.split(':', 1)
    topup_id = int(raw_id)
    if not 0 < topup_id <= shop.MAX_SQLITE_INTEGER:
        return await q.answer(message("bot_resolve_topup"), show_alert=True)
    approved = action == 'topupok'
    try:
        resolved = shop.resolve_topup(topup_id, approved, q.from_user.id, now())
    except ValueError:
        return await q.answer(message("bot_resolve_topup_2"), show_alert=True)
    if not resolved:
        return await q.answer(message("bot_resolve_topup_3"), show_alert=True)
    await q.answer(message("action_approved" if approved else "action_rejected"))
    try:
        await q.message.edit_reply_markup(reply_markup=None)
    except Exception:
        log.warning('Could not remove action buttons for top-up %s', topup_id)
    uid = resolved['user_id']
    if approved:
        await bot.send_message(uid, message("topup_approved", amount=money(resolved["amount"]), balance=money(balance(uid))))
    else:
        await bot.send_message(uid, message("topup_rejected", topup_id=topup_id))


@dp.callback_query(F.data=='admin')
async def admin_home(q):
    actor = telegram_admin(q.from_user.id)
    if not allows(actor, "admin"): return await q.answer(message("permission_denied"),show_alert=True)
    rows = [
        [(message("button_stats"), "stats"), (message("button_sold_keys"), "soldkeys")],
        [(message("button_customers"), "customers"), (message("button_topup_history"), "topuphist")],
        [(message("button_generate_codes"), "free"), (message("button_free_keys"), "freekeys")],
        [(message("button_pending_topups"), "pendingtop"), (message("button_pending_orders"), "pendingorders")],
        [(message("button_panels"), "panels"), (message("button_wallet_adjust"), "adjust")],
        [(message("button_connections"), "connections")],
        [(message("button_maintenance"), "maintenance")],
        [(message("button_home"), "home")],
    ]
    required = {"stats": "monitoring", "soldkeys": "keys", "customers": "customers",
                "topuphist": "payments", "free": "keys", "freekeys": "keys", "pendingtop": "payments",
                "pendingorders": "keys", "panels": "panels", "adjust": "wallet", "connections": "monitoring",
                "maintenance": "broadcast", "home": "admin"}
    rows = [[(label, action) for label, action in group if allows(actor, required[action])] for group in rows]
    rows = [group for group in rows if group]
    await q.answer()
    await edit(q, message("admin_home"), kb(rows), parse_mode="HTML")

@dp.callback_query(F.data.startswith('connections'))
async def connection_history(q):
    if not callback_admin(q, "monitoring"): return await q.answer(message("permission_denied"),show_alert=True)
    try: offset=max(0,int(q.data.split(':',1)[1])) if ':' in q.data else 0
    except ValueError: offset=0
    with db() as c:
        total=c.execute('SELECT count(*) n FROM connection_events').fetchone()['n']
        rows=c.execute('SELECT * FROM connection_events ORDER BY id DESC LIMIT 10 OFFSET ?',(offset,)).fetchall()
    await q.answer()
    if not rows: return await edit(q,message("bot_connection_history"),kb([[(message("button_back_admin"),'admin')]]))
    entries = []
    for r in rows:
        if r['key_type']=='paid':
            who = r["customer_name"] or message("customer_name_unknown")
            if r["username"]:
                who = message("customer_name_with_username", customer_name=who, username=r["username"])
            owner = message("connection_paid_owner", customer_name=who, customer_id=r["customer_id"], key_id=r["key_id"])
        else:
            owner = message("connection_shared_owner", key_id=r["key_id"], admin_id=r["issuer_admin_id"] or "-")
        app=r['client_app'] or message("connection_app_unknown")
        entries.append(message("connection_history_entry", owner=owner, plan_name=r["plan"] or "-",
                               panel_name=r["panel_name"] or "-", inbound=r["inbound"] or "-",
                               timestamp=r["connected_at"], client_app=app))
    text = message("connection_history_list", total=total, details="\n".join(entries))
    buttons=[]; nav=[]
    if offset>0: nav.append((message("button_previous"),'connections:'+str(max(0,offset-10))))
    if offset+10<total: nav.append((message("button_next"),'connections:'+str(offset+10)))
    if nav: buttons.append(nav)
    buttons.append([(message("button_back_admin"),'admin')])
    await edit(q,text,kb(buttons))


async def broadcast_customers(text):
    with db() as c: ids=[r['id'] for r in c.execute('SELECT id FROM users ORDER BY id').fetchall()]
    delivered=failed=0
    for uid in ids:
        if admin(uid): continue
        try: await bot.send_message(uid,text,parse_mode='HTML'); delivered+=1
        except Exception as e: failed+=1; log.warning('Announcement failed for user %s: %s',uid,e)
        await asyncio.sleep(0.04)
    return delivered,failed
async def set_maintenance(enabled):
    set_setting('maintenance_mode','1' if enabled else '0')
    return await broadcast_customers(message("maintenance_started" if enabled else "maintenance_ended"))

@dp.callback_query(F.data=='maintenance')
async def maintenance_menu(q):
    if not callback_admin(q, "broadcast"): return await q.answer(message("permission_denied"),show_alert=True)
    status=message("maintenance_status_on") if maintenance_active() else message("maintenance_status_off")
    await q.answer(); await edit(q,message("bot_maintenance_menu", status=status),kb([[(message("button_maintenance_stop"),'maint:on')],[(message("button_maintenance_resume"),'maint:off')],[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data=='maint:on')
async def maintenance_enable_callback(q):
    if not callback_admin(q, "broadcast"): return await q.answer(message("permission_denied"),show_alert=True)
    if maintenance_active(): return await q.answer(message("bot_maintenance_enable_callback"),show_alert=True)
    await q.answer(message("bot_maintenance_enable_callback_2"))
    delivered,failed=await set_maintenance(True)
    await edit(q,message("maintenance_admin_started", delivered=delivered, failed=failed),kb([[(message("button_maintenance_resume"),'maint:off')],[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data=='maint:off')
async def maintenance_disable_callback(q):
    if not callback_admin(q, "broadcast"): return await q.answer(message("permission_denied"),show_alert=True)
    if not maintenance_active(): return await q.answer(message("bot_maintenance_disable_callback"),show_alert=True)
    await q.answer(message("bot_maintenance_disable_callback_2"))
    delivered,failed=await set_maintenance(False)
    await edit(q,message("maintenance_admin_ended", delivered=delivered, failed=failed),kb([[(message("button_maintenance_start"),'maint:on')],[(message("button_back_admin"),'admin')]]))

@dp.message(Command('maint_on'))
async def maintenance_enable_command(m):
    if not admin(m.from_user.id, "broadcast"): return await m.answer(message("admin_only"))
    if maintenance_active(): return await m.answer(message("bot_maintenance_enable_callback"))
    await m.answer(message("bot_maintenance_enable_command"))
    delivered,failed=await set_maintenance(True)
    await m.answer(message("maintenance_command_started", delivered=delivered, failed=failed))

@dp.message(Command('maint_off'))
async def maintenance_disable_command(m):
    if not admin(m.from_user.id, "broadcast"): return await m.answer(message("admin_only"))
    if not maintenance_active(): return await m.answer(message("bot_maintenance_disable_callback"))
    await m.answer(message("bot_maintenance_disable_command"))
    delivered,failed=await set_maintenance(False)
    await m.answer(message("maintenance_command_ended", delivered=delivered, failed=failed))

@dp.message(Command('files'))
async def project_files_command(m):
    if not admin(m.from_user.id, "owner"): return await m.answer(message("admin_only"))
    await m.answer(message("bot_project_files_command"))


@dp.callback_query((F.data=='projectfiles') | F.data.startswith('projectfile:'))
async def project_files_menu(q):
    if not callback_admin(q, "owner"): return await q.answer(message("permission_denied"),show_alert=True)
    await q.answer(message("bot_project_files_menu"), show_alert=True)


@dp.callback_query(F.data=='stats')
async def stats(q):
    if not callback_admin(q, "monitoring"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c: u=c.execute('SELECT count(*) n FROM users').fetchone()['n']; top=c.execute('SELECT count(*) n FROM topups WHERE status="pending"').fetchone()['n']; o=c.execute('SELECT count(*) n FROM orders WHERE status="awaiting_admin"').fetchone()['n']; sale=c.execute('SELECT coalesce(sum(amount),0) n FROM orders WHERE status="completed"').fetchone()['n']; free=c.execute('SELECT count(*) n FROM free_keys WHERE deleted_at IS NULL').fetchone()['n']
    await q.answer(); await edit(q,message("bot_stats", u=u, top=top, o=o, amount=money(sale), free=free),kb([[(message("button_back_admin"),'admin')]]))
@dp.callback_query(F.data.startswith('customers'))
async def customer_list(q):
    if not callback_admin(q, "customers"): return await q.answer(message("permission_denied"),show_alert=True)
    try: offset=max(0,int(q.data.split(':',1)[1])) if ':' in q.data else 0
    except ValueError: offset=0
    with db() as c:
        total=c.execute('SELECT count(*) n FROM users').fetchone()['n']
        rows=c.execute('SELECT id,name,username,balance FROM users ORDER BY created DESC,id DESC LIMIT 10 OFFSET ?',(offset,)).fetchall()
    await q.answer()
    if not rows: return await edit(q,message("bot_customer_list"),kb([[(message("button_back_admin"),'admin')]]))
    buttons=[]
    for r in rows:
        name = r["name"] or message("customer_name_absent")
        label = (message("button_customer_with_username", customer_name=name, username=r["username"])
                 if r["username"] else message("button_customer_with_id", customer_name=name, customer_id=r["id"]))
        buttons.append([(label,f'cust:{r["id"]}')])
    nav=[]
    if offset>0: nav.append((message("button_previous"),'customers:'+str(max(0,offset-10))))
    if offset+10<total: nav.append((message("button_next"),'customers:'+str(offset+10)))
    if nav: buttons.append(nav)
    buttons.append([(message("button_back_admin"),'admin')])
    await edit(q,message("bot_customer_list_2", total=total, detail=offset//10+1),kb(buttons))

@dp.callback_query(F.data.startswith('cust:'))
async def customer_detail(q):
    if not callback_admin(q, "customers"): return await q.answer(message("permission_denied"),show_alert=True)
    try: uid=int(q.data.split(':',1)[1])
    except ValueError: return await q.answer(message("bot_customer_detail"),show_alert=True)
    with db() as c:
        u=c.execute('SELECT * FROM users WHERE id=?',(uid,)).fetchone()
        if not u: return await q.answer(message("bot_customer_detail_2"),show_alert=True)
        tops=c.execute('SELECT status,count(*) n,coalesce(sum(amount),0) amount FROM topups WHERE user_id=? GROUP BY status',(uid,)).fetchall()
        orders=c.execute('SELECT status,count(*) n,coalesce(sum(amount),0) amount FROM orders WHERE user_id=? GROUP BY status',(uid,)).fetchall()
        recent_top=c.execute('SELECT id,amount,status,created FROM topups WHERE user_id=? ORDER BY id DESC LIMIT 5',(uid,)).fetchall()
        recent_orders=c.execute('SELECT id,plan,months,devices,amount,status,created,deleted_at,plan_id,quota_gb,validity_days,price_mmk,device_limit FROM orders WHERE user_id=? ORDER BY id DESC LIMIT 5',(uid,)).fetchall()
        frees=c.execute('SELECT count(*) n FROM free_keys WHERE user_id=? AND deleted_at IS NULL',(uid,)).fetchone()['n']
    topmap={r['status']:r for r in tops}; ordermap={r['status']:r for r in orders}
    approved=topmap.get('approved'); pending=topmap.get('pending')
    completed=ordermap.get('completed')
    username='@'+u['username'] if u['username'] else message("customer_username_unknown")
    first_last=' '.join(x for x in (u['first_name'],u['last_name']) if x) or u['name'] or '-'
    top_history = "\n".join(message("customer_topup_history_entry", topup_id=r["id"], amount=money(r["amount"]),
                                    status=status_label(r["status"]), timestamp=r["created"][:10]) for r in recent_top)
    order_history = "\n".join(order_history_entry(r, "admin_order_history_entry") for r in recent_orders)
    until=active_pause(uid)
    pause_line = (message("admin_customer_paused", timestamp=until.strftime("%Y-%m-%d %H:%M UTC"))
                  if until else message("admin_customer_active"))
    text = message(
        "admin_customer_profile", customer_name=u["name"] or "-", first_last=first_last, username=username,
        customer_id=uid, timestamp=u["created"], balance=money(u["balance"]),
        approved_count=approved["n"] if approved else 0, approved_amount=money(approved["amount"] if approved else 0),
        pending_count=pending["n"] if pending else 0, pending_amount=money(pending["amount"] if pending else 0),
        order_count=completed["n"] if completed else 0, order_amount=money(completed["amount"] if completed else 0),
        free_count=frees, topups=top_history or message("admin_customer_no_topups"),
        orders=order_history or message("admin_customer_no_orders"), status=pause_line)
    pause_button=(message("button_customer_resume"),f'custresume:{uid}') if until else (message("button_customer_pause"),f'custpause:{uid}')
    await q.answer()
    await edit(q,text,kb([[pause_button],[(message("button_customer_balance"),f'adjcust:{uid}')],[(message("button_customer_list"),'customers')],[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data.startswith('custpause:'))
async def customer_pause_menu(q):
    if not callback_admin(q, "customers"): return await q.answer(message("permission_denied"),show_alert=True)
    try: uid=int(q.data.split(':',1)[1])
    except ValueError: return await q.answer(message("bot_customer_detail"),show_alert=True)
    with db() as c: exists=c.execute('SELECT 1 FROM users WHERE id=?',(uid,)).fetchone()
    if not exists: return await q.answer(message("bot_customer_detail_2"),show_alert=True)
    buttons = [
        [(message("button_pause_minutes", duration="၁၀"), f"custpausefor:{uid}:10"),
         (message("button_pause_hours", duration="၁"), f"custpausefor:{uid}:60")],
        [(message("button_pause_hours", duration="၆"), f"custpausefor:{uid}:360"),
         (message("button_pause_hours", duration="၂၄"), f"custpausefor:{uid}:1440")],
        [(message("button_back_customer"), f"cust:{uid}")],
    ]
    await q.answer()
    await edit(q, message("bot_customer_pause_menu", customer_id=uid), kb(buttons))

@dp.callback_query(F.data.startswith('custpausefor:'))
async def customer_pause_apply(q):
    if not callback_admin(q, "customers"): return await q.answer(message("permission_denied"),show_alert=True)
    try: _,uid_s,minutes_s=q.data.split(':'); uid=int(uid_s); minutes=int(minutes_s)
    except ValueError: return await q.answer(message("bot_customer_pause_apply"),show_alert=True)
    if minutes not in (10,60,360,1440): return await q.answer(message("bot_customer_pause_apply_2"),show_alert=True)
    with db() as c: u=c.execute('SELECT name FROM users WHERE id=?',(uid,)).fetchone()
    if not u: return await q.answer(message("bot_customer_detail_2"),show_alert=True)
    until=pause_customer(uid,minutes,u['name'] or 'Customer')
    await q.answer(message("bot_customer_pause_apply_3"))
    try: await bot.send_message(uid,message("customer_paused_by_admin", timestamp=until.strftime("%Y-%m-%d %H:%M UTC")))
    except Exception as e: log.warning('Could not notify paused customer %s: %s',uid,e)
    await edit(q,message("bot_customer_pause_apply_4", customer_id=uid, minutes=minutes, detail=until.strftime("%Y-%m-%d %H:%M UTC")),kb([[(message("button_customer_resume"),f'custresume:{uid}')],[(message("button_customer_details"),'cust:'+str(uid))],[(message("button_customer_list"),'customers')]]))

@dp.callback_query(F.data.startswith('custresume:'))
async def customer_resume(q):
    if not callback_admin(q, "customers"): return await q.answer(message("permission_denied"),show_alert=True)
    try: uid=int(q.data.split(':',1)[1])
    except ValueError: return await q.answer(message("bot_customer_detail"),show_alert=True)
    if not resume_customer(uid): return await q.answer(message("bot_customer_detail_2"),show_alert=True)
    await q.answer(message("bot_customer_resume"))
    try: await bot.send_message(uid,message("bot_customer_resume_2"))
    except Exception as e: log.warning('Could not notify resumed customer %s: %s',uid,e)
    await edit(q,message("bot_customer_resume_3", customer_id=uid),kb([[(message("button_customer_details"),f'cust:{uid}')],[(message("button_customer_list"),'customers')]]))

@dp.callback_query(F.data.startswith('adjcust:'))
async def adjust_customer_start(q,state):
    if not callback_admin(q, "wallet"): return await q.answer(message("permission_denied"),show_alert=True)
    uid=int(q.data.split(':',1)[1]); await state.update_data(target_uid=uid); await state.set_state(Flow.admin_amount)
    await q.answer(); await q.message.answer(message("bot_adjust_customer_start", customer_id=uid))

@dp.callback_query(F.data=='topuphist')
async def topup_history(q):
    if not callback_admin(q, "payments"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c:
        rows=c.execute('''SELECT t.*,u.name,u.username FROM topups t LEFT JOIN users u ON u.id=t.user_id ORDER BY t.id DESC LIMIT 20''').fetchall()
    await q.answer()
    if not rows: return await edit(q,message("bot_topup_history"),kb([[(message("button_back_admin"),'admin')]]))
    await edit(q,message("bot_topup_history_2"))
    for r in rows:
        name = r["name"] or message("customer_name_absent")
        who = (message("customer_name_with_username", customer_name=name, username=r["username"])
               if r["username"] else message("customer_name_with_id", customer_name=name, customer_id=r["user_id"]))
        caption = message("admin_topup_history", topup_id=r["id"], customer_name=who,
                          customer_id=r["user_id"], amount=money(r["amount"]), status=status_label(r["status"]),
                          timestamp=r["created"], payment=payment_snapshot(r))
        markup = topup_controls(r['id']) if r['status'] == 'pending' else None
        if r['proof_file']: await bot.send_photo(q.from_user.id,photo=r['proof_file'],caption=caption,reply_markup=markup)
        else: await bot.send_message(q.from_user.id,caption,reply_markup=markup)
    await q.message.answer(message("bot_topup_history_3"),reply_markup=kb([[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data=='pendingtop')
async def pendingtop(q):
    if not callback_admin(q, "payments"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c: rows=c.execute('SELECT t.*,u.name,u.username FROM topups t LEFT JOIN users u ON u.id=t.user_id WHERE t.status="pending" ORDER BY t.id').fetchall()
    await q.answer()
    if not rows: return await edit(q,message("bot_pendingtop"),kb([[(message("button_back_admin"),'admin')]]))
    for r in rows:
        await q.message.answer(message("bot_pendingtop_2", detail=r["id"], detail_2=r["name"] or message("customer_name_absent"), detail_3=r["username"] or "-", detail_4=r["user_id"], amount=money(r["amount"]), detail_5=payment_snapshot(r)))
        if r['proof_file']: await bot.send_photo(q.from_user.id,photo=r['proof_file'],reply_markup=topup_controls(r['id']))
@dp.callback_query(F.data=='pendingorders')
async def pendingorders(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c: rows=c.execute('SELECT * FROM orders WHERE status="awaiting_admin" ORDER BY id').fetchall()
    await q.answer()
    if not rows: return await edit(q,message("bot_pendingorders"),kb([[(message("button_back_admin"),'admin')]]))
    for r in rows: await q.message.answer(message("bot_pendingorders_2", detail=r["id"], detail_2=r["user_id"], plan=order_terms(r), amount=money(r["amount"])),reply_markup=kb([[(message("button_select_inbound"),'order:'+str(r['id']))]]))

@dp.callback_query(F.data=='panels')
async def panels_menu(q):
    if not callback_admin(q, "panels"): return await q.answer(message("permission_denied"),show_alert=True)
    rows=panel_rows(); await q.answer()
    entries = "\n".join(message("panel_list_entry", panel_id=r["id"], panel_name=r["name"],
                                management_url=r["base_url"], status=message("action_enable" if r["enabled"] else "action_disable"))
                        for r in rows)
    text = message("admin_panel_list", details=entries) if rows else message("admin_panel_list_empty")
    buttons=[[(message("button_panel_add"),'paneladd')]]
    for r in rows:
        buttons.append([(message("button_panel_test", panel_name=r["name"]),f'paneltest:{r["id"]}'),(message("button_panel_toggle", action=message("action_disable" if r["enabled"] else "action_enable"), panel_id=r["id"]),f'paneltoggle:{r["id"]}')])
        buttons.append([(message("button_panel_remove", panel_id=r["id"]),f'paneldelete:{r["id"]}')])
    buttons.append([(message("button_back_admin"),'admin')]); await edit(q,text,kb(buttons))
@dp.callback_query(F.data=='paneladd')
async def panel_add_start(q,state):
    if not callback_admin(q, "panels", web_for_totp=True): return await q.answer(message("permission_denied"),show_alert=True)
    await q.answer(); await state.set_state(Flow.panel_name); await q.message.answer(message("bot_panel_add_start"))
@dp.message(Flow.panel_name)
async def panel_name(m,state):
    if not admin(m.from_user.id, "panels", web_for_totp=True):
        await state.clear()
        return await m.answer(message("admin_only"))
    await state.update_data(pname=m.text.strip()[:50]); await state.set_state(Flow.panel_url); await m.answer(message("bot_panel_name"))
@dp.message(Flow.panel_url)
async def panel_url(m,state):
    if not admin(m.from_user.id, "panels", web_for_totp=True):
        await state.clear()
        return await m.answer(message("admin_only"))
    url=m.text.strip().rstrip('/')
    if not url.startswith('https://'): return await m.answer(message("bot_panel_url"))
    await state.update_data(purl=url); await state.set_state(Flow.panel_user); await m.answer(message("bot_panel_url_2"))
@dp.message(Flow.panel_user)
async def panel_user(m,state):
    if not admin(m.from_user.id, "panels", web_for_totp=True):
        await state.clear()
        return await m.answer(message("admin_only"))
    await state.update_data(puser=m.text.strip()); await state.set_state(Flow.panel_pass); await m.answer(message("bot_panel_user"))
@dp.message(Flow.panel_pass)
async def panel_pass(m,state):
    if not admin(m.from_user.id, "panels", web_for_totp=True):
        await state.clear()
        return await m.answer(message("admin_only"))
    await state.update_data(ppass=m.text); await state.set_state(Flow.panel_host)
    try: await m.delete()
    except: pass
    await m.answer(message("bot_panel_pass"))
@dp.message(Flow.panel_host)
async def panel_host(m,state):
    if not admin(m.from_user.id, "panels", web_for_totp=True):
        await state.clear()
        return await m.answer(message("admin_only"))
    d=await state.get_data(); host=None if m.text.strip().lower()=='same' else m.text.strip()
    if host and any(ch in host for ch in '/ @?#'): return await m.answer(message("bot_panel_host"))
    pending={'name':d['pname'],'base_url':d['purl'],'username':d['puser'],'password':d['ppass'],'share_host':host or None}
    try:
        async with await client_panel(pending) as api: ins=await api.inbounds()
        if not admin(m.from_user.id, "panels", web_for_totp=True): return await m.answer(message("admin_only"))
        token=fernet.encrypt(pending['password'].encode()).decode()
        with db() as c: cur=c.execute('INSERT INTO panels(name,base_url,username,password_enc,share_host,created) VALUES(?,?,?,?,?,?)',(pending['name'],pending['base_url'],pending['username'],token,pending['share_host'],now())); pid=cur.lastrowid
        await m.answer(message("bot_panel_host_2", panel_id=pid, total=len(ins)),reply_markup=kb([[(message("button_panel_menu"),'panels')],[(message("button_admin_tools"),'admin')]]))
    except Exception as e: await m.answer(message("bot_panel_host_3", error=telegram_error(e)),reply_markup=kb([[(message("button_panel_menu"),'panels')]]))
    finally: await state.clear()
@dp.callback_query(F.data.startswith('paneltest:'))
async def panel_test(q):
    if not callback_admin(q, "panels"): return await q.answer(message("permission_denied"),show_alert=True)
    pid=int(q.data.split(':')[1]); await q.answer(message("bot_panel_test"))
    try:
        p=panel_by_id(pid)
        async with await client_panel(p) as api: ins=await api.inbounds()
        await q.message.answer(message("bot_panel_test_2", panel_name=p["name"], total=len(ins)))
    except Exception as e: await q.message.answer(message("bot_panel_test_3", error=telegram_error(e)))
@dp.callback_query(F.data.startswith('paneltoggle:'))
async def panel_toggle(q):
    if not callback_admin(q, "panels"): return await q.answer(message("permission_denied"),show_alert=True)
    pid=int(q.data.split(':')[1])
    with db() as c: c.execute('UPDATE panels SET enabled=1-enabled WHERE id=?',(pid,))
    await q.answer(message("bot_panel_toggle")); await panels_menu(q)

def panel_key_usage(pid):
    with db() as c:
        paid=c.execute('SELECT count(*) n FROM orders WHERE panel_id=? AND client_info IS NOT NULL',(pid,)).fetchone()['n']
        free=c.execute('SELECT count(*) n FROM free_keys WHERE panel_id=? AND client_info IS NOT NULL',(pid,)).fetchone()['n']
    return paid+free

@dp.callback_query(F.data.startswith('paneldelete:'))
async def panel_delete_start(q):
    if not callback_admin(q, "panels"): return await q.answer(message("permission_denied"),show_alert=True)
    try: pid=int(q.data.split(':',1)[1])
    except ValueError: return await q.answer(message("bot_panel_delete_start"),show_alert=True)
    # Deletion only removes the saved panel row. Do not decrypt credentials
    # here: an old record must remain removable even if FERNET_KEY changed.
    with db() as c: p=c.execute('SELECT id,name FROM panels WHERE id=?',(pid,)).fetchone()
    if not p: return await q.answer(message("bot_panel_delete_start_2"),show_alert=True)
    used=panel_key_usage(pid); await q.answer()
    linked=(message("panel_remove_linked_warning", count=used) if used else '')
    await q.message.answer(message("bot_panel_delete_start_3", linked=linked, panel_id=pid, panel_name=p["name"]),reply_markup=kb([[(message("button_confirm_panel_remove"),f'paneldeleteconfirm:{pid}')],[(message("button_cancel_delete"),'panels')]]))

@dp.callback_query(F.data.startswith('paneldeleteconfirm:'))
async def panel_delete_confirm(q):
    if not callback_admin(q, "panels"): return await q.answer(message("permission_denied"),show_alert=True)
    try: pid=int(q.data.split(':',1)[1])
    except ValueError: return await q.answer(message("bot_panel_delete_start"),show_alert=True)
    used=panel_key_usage(pid)
    with db() as c: cur=c.execute('DELETE FROM panels WHERE id=?',(pid,))
    if cur.rowcount!=1: return await q.answer(message("bot_panel_delete_confirm"),show_alert=True)
    await q.answer(message("bot_panel_delete_confirm_2"))
    note=message("panel_removed_linked_warning", count=used) if used else ''
    await q.message.edit_text(message("bot_panel_delete_confirm_3", panel_id=pid, note=note),reply_markup=kb([[(message("button_panel_list"),'panels')],[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data.startswith('order:'))
async def order_choose_panel(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    oid=int(q.data.split(':')[1])
    with db() as c: r=c.execute('SELECT * FROM orders WHERE id=? AND status="awaiting_admin"',(oid,)).fetchone()
    ps=panel_rows(True); await q.answer()
    if not r: return await q.message.answer(message("bot_order_choose_panel"))
    if not ps: return await q.message.answer(message("bot_order_choose_panel_2"))
    with db() as c: notified=c.execute('UPDATE orders SET waiting_notified=1 WHERE id=? AND status="awaiting_admin" AND waiting_notified=0',(oid,)).rowcount==1
    if notified:
        try: await bot.send_message(r['user_id'],message("order_waiting_inbound", order_id=oid))
        except Exception as e: log.warning('Could not send order wait notice to %s: %s',r['user_id'],e)
    buttons = [[(message("button_panel_name", panel_name=p["name"]), f'pickpanel:order:{oid}:{p["id"]}')] for p in ps]
    await q.message.answer(message("bot_order_choose_panel_3", order_id=oid), reply_markup=kb(buttons))
@dp.callback_query(F.data.startswith('pickpanel:'))
async def pick_panel(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    _,typ,ref,pid=q.data.split(':'); pid=int(pid); await q.answer(message("bot_pick_panel"))
    try:
        p=panel_by_id(pid)
        async with await client_panel(p) as api: ins=await api.inbounds()
        # Pack action reference into callback; IDs are small integers.
        if not ins: return await q.message.answer(message("bot_pick_panel_2"))
        action=f'o{ref}' if typ=='order' else (f'b{ref}' if typ=='batch' else f'f{ref}')
        await q.message.answer(message("bot_pick_panel_3", panel_name=p["name"]),reply_markup=inbound_picker(ins,action,pid))
    except Exception as e: await q.message.answer(message("bot_pick_panel_4", error=telegram_error(e)))
@dp.callback_query(F.data.startswith('inb:'))
async def pick_inbound(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    _,action,pid_s,iid_s=q.data.split(':'); pid=int(pid_s); iid=int(iid_s); await q.answer(message("bot_panel_test"))
    try:
        p=panel_by_id(pid)
        if action.startswith('o'):
            oid=int(action[1:])
            with db() as c: r=c.execute('SELECT * FROM orders WHERE id=? AND status="awaiting_admin"',(oid,)).fetchone()
            if not r: return await q.message.answer(message("bot_pick_inbound"))
            with db() as c:
                claimed=c.execute('UPDATE orders SET status="provisioning" WHERE id=? AND status="awaiting_admin"',(oid,))
                if claimed.rowcount != 1: return await q.message.answer(message("bot_pick_inbound_2"))
            try:
                quota = shop.quota_bytes(r['quota_gb']) if r['plan_id'] is not None else None
                info = await provision(p, iid, r['user_id'], r['plan'], r['months'], r['devices'],
                                       str(oid), duration_days=r['validity_days'], quota_bytes=quota)
                log_order_client(oid,r['user_id'],pid,iid,info)
                await send_client(r['user_id'], info, oid, quota_bytes=quota)
                await q.message.answer(message("bot_pick_inbound_3", order_id=oid, inbound=info["inbound"], expiry=info["expiry_text"]))
            except Exception as e:
                with db() as c: c.execute('UPDATE orders SET status="awaiting_admin" WHERE id=? AND status="provisioning"',(oid,))
                raise e
        elif action.startswith('b'):
            batch_id=action[1:]
            with db() as c:
                rows=c.execute('''SELECT r.code,r.free_key_id FROM redeem_codes r JOIN free_keys f ON f.id=r.free_key_id
                    WHERE r.batch_id=? AND r.used_by IS NULL AND f.client_info IS NULL AND f.deleted_at IS NULL ORDER BY r.free_key_id''',(batch_id,)).fetchall()
                if not rows: return await q.message.answer(message("bot_pick_inbound_4"))
                changed=c.execute('''UPDATE free_keys SET panel_id=?,inbound_id=? WHERE id IN (SELECT free_key_id FROM redeem_codes WHERE batch_id=? AND used_by IS NULL) AND client_info IS NULL AND deleted_at IS NULL''',(pid,iid,batch_id)).rowcount
            codes="\n".join(message("redeem_code_entry", redeem_code=r["code"]) for r in rows)
            await q.message.answer(message("bot_pick_inbound_5", codes=codes))
        else:
            freeid=int(action[1:])
            with db() as c:
                r=c.execute('SELECT * FROM free_keys WHERE id=? AND client_info IS NULL AND deleted_at IS NULL',(freeid,)).fetchone()
                code_row=c.execute('SELECT code FROM redeem_codes WHERE free_key_id=? AND used_by IS NULL',(freeid,)).fetchone()
                if not r: return await q.message.answer(message("bot_pick_inbound_6"))
                if not code_row: return await q.message.answer(message("bot_pick_inbound_7"))
                changed=c.execute('UPDATE free_keys SET panel_id=?,inbound_id=? WHERE id=? AND client_info IS NULL AND deleted_at IS NULL',(pid,iid,freeid)).rowcount
            if changed!=1: return await q.message.answer(message("bot_pick_inbound_8"))
            await q.message.answer(message("bot_pick_inbound_9", redeem_code=code_row["code"]))
    except Exception as e: await q.message.answer(message("bot_pick_inbound_10", error=telegram_error(e)))

@dp.callback_query(F.data.startswith('refund:'))
async def disabled_refund_callback(q):
    if not callback_admin(q, "wallet"): return await q.answer(message("permission_denied"),show_alert=True)
    await q.answer(message("bot_disabled_refund_callback"),show_alert=True)

def create_free_request(admin_id):
    with db() as c:
        cur=c.execute('INSERT INTO free_keys(admin_id,user_id,created) VALUES(?,?,?)',(admin_id,0,now()))
        return cur.lastrowid

async def begin_free_key(admin_id,state,send):
    await state.clear()
    freeid=create_free_request(admin_id)
    await state.update_data(freeid=freeid,freeuid=0)
    await state.set_state(Flow.free_plan)
    await send(message("free_key_region_prompt"),reply_markup=kb([[(message("button_region_jp"),'freeplan:jp'),(message("button_region_sg"),'freeplan:sg')]]))

@dp.message(Command('freekey'))
async def free_key_command(m,state):
    await m.answer(message("bot_free_key_command"))

@dp.message(Command('redeem'))
async def redeem_free_key_command(m,state):
    parts=(m.text or '').split(maxsplit=1)
    if not admin(m.from_user.id, "keys"):
        if len(parts)!=2: return await m.answer(message("bot_redeem_free_key_command"))
        return await redeem_customer_code(m,parts[1].strip())
    if len(parts)!=2 or parts[1].strip().upper()!='GENERATED':
        return await m.answer(message("bot_redeem_free_key_command_2"))
    await state.clear()
    await state.update_data(redeem_batch=True)
    await state.set_state(Flow.free_plan)
    await m.answer(message("bot_redeem_free_key_command_3"),reply_markup=kb([[(message("button_region_jp"),'freeplan:jp'),(message("button_region_sg"),'freeplan:sg')]]))

@dp.callback_query(F.data=='free')
async def free_start(q,state):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    await q.answer(); await q.message.answer(message("bot_free_start"))

@dp.callback_query(F.data.startswith('freeplan:'))
async def free_plan(q,state):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    plan=q.data.split(':',1)[1]
    if plan not in LEGACY_REGIONS: return await q.answer(message("bot_free_plan"),show_alert=True)
    await state.update_data(freeplan=plan,free_days_value=30); await state.set_state(Flow.free_days); await q.answer()
    await edit(q,message("bot_free_plan_2"),free_days_keyboard(30))

def free_days_keyboard(days):
    days=max(1,min(3650,int(days)))
    return kb([
        [(message("button_change_days", days=f"−{abs(delta)}"), f"freeday:{delta}") for delta in (-365, -30, -7, -1)],
        [(message("button_change_days", days=f"+{delta}"), f"freeday:{delta}") for delta in (1, 7, 30, 365)],
        [('7','freeday:set:7'),('14','freeday:set:14'),('30','freeday:set:30'),('60','freeday:set:60'),('90','freeday:set:90')],
        [('180','freeday:set:180'),('365','freeday:set:365'),('730','freeday:set:730'),('1825','freeday:set:1825'),('3650','freeday:set:3650')],
        [(message("button_confirm_days", days=days),'freeday:confirm')],
        [(message("button_cancel"),'freeday:cancel')]
    ])

@dp.callback_query(F.data.startswith('freeday:'))
async def free_days_button(q,state):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    if await state.get_state()!=Flow.free_days.state: return await q.answer(message("bot_free_days_button"),show_alert=True)
    data=await state.get_data(); freeid=int(data.get('freeid',0)); creator=q.from_user.id
    action=q.data.split(':',1)[1]
    if action=='cancel':
        with db() as c: c.execute('UPDATE free_keys SET deleted_at=? WHERE id=? AND admin_id=? AND client_info IS NULL',(now(),freeid,creator))
        await state.clear(); await q.answer(message("bot_free_days_button_3")); await edit(q,message("bot_free_days_button_2"),kb([[(message("button_back_admin"),'admin')]])); return
    if action=='confirm':
        days=max(1,min(3650,int(data.get('free_days_value',30)))); plan=data.get('freeplan')
        if plan not in LEGACY_REGIONS: return await q.answer(message("bot_free_days_button_4"),show_alert=True)
        if not data.get('redeem_batch'): return await q.answer(message("bot_free_days_button_5"),show_alert=True)
        ps=panel_rows(True)
        if not ps:
            await state.clear(); await q.answer()
            return await edit(q,message("bot_free_days_button_6"),kb([[(message("button_back_admin"),'admin')]]))
        batch_id=secrets.token_hex(8).upper()
        created=[]
        with db() as c:
            for _ in range(5):
                code='FREE-'+secrets.token_hex(5).upper()
                while c.execute('SELECT 1 FROM redeem_codes WHERE code=?',(code,)).fetchone(): code='FREE-'+secrets.token_hex(5).upper()
                cur=c.execute('INSERT INTO free_keys(admin_id,user_id,plan,months,devices,created,duration_days) VALUES(?,?,?,NULL,?,?,?)',(creator,0,plan,1,now(),days))
                freeid=cur.lastrowid
                c.execute('INSERT INTO redeem_codes(code,admin_id,free_key_id,batch_id,created) VALUES(?,?,?,?,?)',(code,creator,freeid,batch_id,now()))
                created.append(code)
        await state.clear()
        await q.answer()
        buttons = [[(message("button_panel_name", panel_name=p["name"]), f'pickpanel:batch:{batch_id}:{p["id"]}')] for p in ps]
        await edit(q, message("bot_free_days_button_7", plan_name=region_name(plan), days=days), kb(buttons))
        return
    try:
        if action.startswith('set:'): days=int(action.split(':',1)[1])
        else: days=int(data.get('free_days_value',30))+int(action)
        if not 1<=days<=3650: raise ValueError()
    except ValueError: return await q.answer(message("bot_free_days_button_8"),show_alert=True)
    await state.update_data(free_days_value=days); await q.answer(); await edit(q,message("bot_free_days_button_9", days=days),free_days_keyboard(days))

@dp.callback_query(F.data.startswith('keytoggle:'))
async def key_toggle(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    try:
        _,kind,key_id_s,enabled_s=q.data.split(':'); key_id=int(key_id_s); enabled=int(enabled_s)
        if kind not in ('o','f') or enabled not in (0,1): raise ValueError()
    except ValueError: return await q.answer(message("bot_key_toggle"),show_alert=True)
    table='orders' if kind=='o' else 'free_keys'
    condition='status="completed" AND deleted_at IS NULL' if kind=='o' else 'client_info IS NOT NULL AND deleted_at IS NULL'
    with db() as c: r=c.execute(f'SELECT * FROM {table} WHERE id=? AND {condition}',(key_id,)).fetchone()
    if not r: return await q.answer(message("bot_key_toggle_2"),show_alert=True)
    try:
        with renewal_store.key_operation(kind, key_id, legacy=True):
            with db() as c:
                r=c.execute(f'SELECT * FROM {table} WHERE id=? AND {condition}',(key_id,)).fetchone()
            if not r:
                return await q.answer(message("bot_key_toggle_2"), show_alert=True)
            info=json.loads(r['client_info'] or '{}'); email=info.get('email')
            if not email: raise BotDisplayError("error_key_client_missing")
            p=panel_by_id(r['panel_id'])
            async with await client_panel(p) as api: await api.set_client_enabled(r['inbound_id'],email,bool(enabled))
            info['enabled']=bool(enabled)
            with db() as c: c.execute(f'UPDATE {table} SET key_enabled=?,client_info=? WHERE id=?',(enabled,json.dumps(info,ensure_ascii=False),key_id))
        status=message("action_enable") if enabled else message("action_disable")
        await q.answer(message("bot_key_toggle_3", status=status))
        try: await q.message.edit_reply_markup(reply_markup=key_status_markup(kind,key_id,enabled))
        except Exception: pass
        await q.message.answer(message("bot_key_toggle_4", detail=message("key_type_order" if kind=="o" else "key_type_free"), key_id=key_id, status=status))
        if kind=='o':
            try: await bot.send_message(r['user_id'],message("key_toggle_customer", icon=message("key_enabled_icon" if enabled else "key_disabled_icon"), order_id=key_id, status=status))
            except Exception as e: log.warning('Could not notify key owner %s: %s',r['user_id'],e)
    except Exception as e:
        await q.answer(message("bot_key_toggle_5"),show_alert=True)
        await q.message.answer(message("bot_key_toggle_6", detail=message("action_enable") if enabled else message("action_disable"), error=telegram_error(e)))

@dp.callback_query(F.data.startswith('keydel:'))
async def key_delete_prompt(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    try:
        _,kind,key_id_s=q.data.split(':'); key_id=int(key_id_s)
        if kind not in ('o','f'): raise ValueError()
    except ValueError: return await q.answer(message("bot_key_toggle"),show_alert=True)
    table='orders' if kind=='o' else 'free_keys'
    clause='status="completed" AND deleted_at IS NULL' if kind=='o' else 'deleted_at IS NULL'
    with db() as c: r=c.execute(f'SELECT * FROM {table} WHERE id=? AND {clause}',(key_id,)).fetchone()
    if not r: return await q.answer(message("bot_key_delete_prompt"),show_alert=True)
    info=json.loads(r['client_info'] or '{}')
    title=message("key_type_paid") if kind=='o' else message("key_type_free")
    details=message("key_delete_provisioned_warning")
    if not info.get('email'): details=message("key_delete_pending_warning")
    if kind=='o': details+=message("key_delete_no_refund_warning")
    await q.answer()
    await edit(q,message("bot_key_delete_prompt_2", title=title, key_id=key_id, details=details),kb([[(message("button_confirm_key_delete"),f'keydelconfirm:{kind}:{key_id}')],[(message("button_cancel_delete"),f'keydelcancel:{kind}')]]))

@dp.callback_query(F.data.startswith('keydelcancel:'))
async def key_delete_cancel(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    try: kind=q.data.split(':',1)[1]
    except IndexError: kind=''
    await q.answer(message("bot_key_delete_cancel"))
    if kind=='o': return await edit(q,message("bot_key_delete_cancel_2"),kb([[(message("button_sold_keys"),'soldkeys')],[(message("button_back_admin"),'admin')]]))
    await edit(q,message("bot_key_delete_cancel_2"),kb([[(message("button_free_keys"),'freekeys')],[(message("button_back_admin"),'admin')]]))

@dp.callback_query(F.data.startswith('keydelconfirm:'))
async def key_delete_confirm(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    try:
        _,kind,key_id_s=q.data.split(':'); key_id=int(key_id_s)
        if kind not in ('o','f'): raise ValueError()
    except ValueError: return await q.answer(message("bot_key_toggle"),show_alert=True)
    table='orders' if kind=='o' else 'free_keys'
    clause='status="completed" AND deleted_at IS NULL' if kind=='o' else 'deleted_at IS NULL'
    with db() as c: r=c.execute(f'SELECT * FROM {table} WHERE id=? AND {clause}',(key_id,)).fetchone()
    if not r: return await q.answer(message("bot_key_delete_confirm"),show_alert=True)
    await q.answer(message("bot_key_delete_confirm_2"))
    try:
        with renewal_store.key_operation(kind, key_id, legacy=True):
            with db() as c:
                r=c.execute(f'SELECT * FROM {table} WHERE id=? AND {clause}',(key_id,)).fetchone()
            if not r:
                return await q.message.answer(message("bot_key_delete_confirm"))
            info=json.loads(r['client_info'] or '{}')
            if info.get('email'):
                if not r['panel_id'] or not r['inbound_id']: raise BotDisplayError("error_key_panel_missing")
                p=panel_by_id(r['panel_id'])
                async with await client_panel(p) as api:
                    await api.delete_client(r['inbound_id'],info['email'],info.get('uuid') or info.get('id'))
            stamp=now()
            with db() as c:
                changed=c.execute(f'UPDATE {table} SET deleted_at=?,client_info=NULL,key_enabled=0 WHERE id=? AND {clause}',(stamp,key_id)).rowcount
        if not changed: return await q.message.answer(message("bot_key_delete_confirm_3"))
        if kind=='o':
            try: await bot.send_message(r['user_id'],message("key_deleted_customer", order_id=key_id))
            except Exception as e: log.warning('Could not notify deleted key owner %s: %s',r['user_id'],e)
        title=message("key_type_paid") if kind=='o' else message("key_type_free")
        menu='soldkeys' if kind=='o' else 'freekeys'
        await edit(q,message("bot_key_delete_confirm_4", title=title, key_id=key_id),kb([[(message("button_back_history"),''+menu)],[(message("button_back_admin"),'admin')]]))
    except Exception as e:
        await q.message.answer(message("bot_key_delete_confirm_5", error=telegram_error(e)))

@dp.callback_query(F.data=='freekeys')
async def free_history(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c: rs=c.execute('SELECT * FROM free_keys WHERE deleted_at IS NULL ORDER BY id DESC LIMIT 20').fetchall()
    await q.answer()
    if not rs: return await edit(q,message("bot_free_history"),kb([[(message("button_back_admin"),'admin')]]))
    await edit(q,message("bot_free_history_2"))
    for r in rs:
        info=json.loads(r['client_info'] or '{}')
        term=message("duration_days", days=r["duration_days"]) if r['duration_days'] else message("duration_months", months=r["months"] or "-")
        target=message("key_shared") if not r['user_id'] else message("key_customer_target", customer_id=r["user_id"])
        key_state=(message("item_enabled") if r['key_enabled'] else message("item_disabled")) if info.get('email') else message("key_not_provisioned")
        text = html.escape(message("admin_free_key_history", key_id=r["id"], customer_name=target,
            plan_name=r["plan"] or status_label("pending"), term=term, devices=r["devices"] or "-", status=key_state,
            inbound=info.get("inbound", ""), email=info.get("email", ""), expiry=info.get("expiry_text", "")))
        if info.get('subscription_url'): text += subscription_history_link(info["subscription_url"])
        enabled_state=bool(r['key_enabled']) if info.get('email') else None
        await q.message.answer(text,parse_mode='HTML',reply_markup=key_status_markup('f',r['id'],enabled_state))
    await q.message.answer(message("bot_topup_history_3"),reply_markup=kb([[(message("button_back_admin"),'admin')]]))
@dp.callback_query(F.data=='soldkeys')
async def sold_history(q):
    if not callback_admin(q, "keys"): return await q.answer(message("permission_denied"),show_alert=True)
    with db() as c: rs=c.execute('''SELECT o.*,u.name AS buyer_name,u.username AS buyer_username
        FROM orders o LEFT JOIN users u ON u.id=o.user_id
        WHERE o.status="completed" AND o.deleted_at IS NULL ORDER BY o.id DESC LIMIT 20''').fetchall()
    await q.answer()
    if not rs: return await edit(q,message("bot_sold_history"),kb([[(message("button_back_admin"),'admin')]]))
    for r in rs:
        info=json.loads(r['client_info'] or '{}')
        username='@'+r['buyer_username'] if r['buyer_username'] else message("customer_username_absent")
        buyer = message("customer_full_identity", customer_name=r["buyer_name"] or message("customer_name_absent"),
                        username=username, customer_id=r["user_id"])
        text = html.escape(message("admin_sold_key_history", customer_name=buyer, order_id=r["id"],
                                   plan=order_terms(r), amount=money(r["amount"]),
                                   status=message("item_enabled") if r["key_enabled"] else message("item_disabled"),
                                   inbound=info.get("inbound", ""), key_reference=info.get("email", ""),
                                   expiry_date=info.get("expiry_text", "")))
        if info.get('subscription_url'): text += subscription_history_link(info["subscription_url"])
        controls=[]
        if info.get('email'): controls.append([( message("button_key_disable") if r['key_enabled'] else message("button_key_enable"),f'keytoggle:o:{r["id"]}:{0 if r["key_enabled"] else 1}')])
        controls.append([(message("button_key_delete"),f'keydel:o:{r["id"]}')])
        controls.append([(message("button_customer_account", customer_id=r["user_id"]),f'cust:{r["user_id"]}')])
        await q.message.answer(text,parse_mode='HTML',reply_markup=kb(controls))

@dp.callback_query(F.data=='adjust')
async def adjust_start(q,state):
    if not callback_admin(q, "wallet"): return await q.answer(message("permission_denied"),show_alert=True)
    await q.answer(); await state.update_data(target_uid=None); await state.set_state(Flow.admin_amount); await q.message.answer(message("bot_adjust_start"))
@dp.message(Flow.admin_amount)
async def adjust_apply(m,state):
    if not admin(m.from_user.id, "wallet"):
        await state.clear()
        return
    data=await state.get_data()
    try:
        if data.get('target_uid') is not None: uid=int(data['target_uid']); delta=int(m.text)
        else: uid,delta=map(int,m.text.split())
        assert delta!=0
    except: return await m.answer(message("bot_adjust_apply"))
    with db() as c:
        c.execute('INSERT INTO users(id,name,created) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING',(uid,'Customer',now())); b=c.execute('SELECT balance FROM users WHERE id=?',(uid,)).fetchone()['balance']
        if b+delta<0: return await m.answer(message("bot_adjust_apply_2"))
        c.execute('UPDATE users SET balance=balance+? WHERE id=?',(delta,uid)); c.execute('INSERT INTO ledger(user_id,delta,note,admin_id,created) VALUES(?,?,?,?,?)',(uid,delta,'Admin adjustment',m.from_user.id,now()))
    await state.clear(); await m.answer(message("bot_adjust_apply_3", balance=money(balance(uid))))
    try: await bot.send_message(uid,message("wallet_adjusted", amount=money(abs(delta)), action=message("wallet_add") if delta > 0 else message("wallet_subtract"), balance=money(balance(uid))))
    except: pass

def renewal_pager(prefix, offset, more, back):
    buttons = []
    if offset:
        buttons.append((message("button_renew_prev"), f'{prefix}:{max(0, offset - renewal_store.PAGE_SIZE)}'))
    if more:
        buttons.append((message("button_renew_next"), f'{prefix}:{offset + renewal_store.PAGE_SIZE}'))
    return ([buttons] if buttons else []) + [back]


@dp.callback_query((F.data == "my-keys") | F.data.regexp(r"^my-keys:[0-9]{1,9}$"))
async def my_keys(q):
    if not isinstance(q.message, Message) or q.message.chat.type != "private" or q.message.chat.id != q.from_user.id:
        return await q.answer(message("private_chat_required"), show_alert=True)
    user_id = q.from_user.id
    offset = int(q.data.partition(":")[2] or 0)
    rows = await asyncio.to_thread(renewal_store.customer_keys, user_id, offset)
    visible = rows[:renewal_store.PAGE_SIZE]

    async def present(row, usage):
        owned = await asyncio.to_thread(renewal_store.customer_key, user_id, row["kind"], row["id"])
        if owned is None:
            return
        try:
            info = renewal_store.client_info(owned)
        except renewal_store.RenewalError:
            info = {}
        if usage is None:
            remaining = quota = days = expiry = message("key_usage_unavailable")
        else:
            remaining = usage["remaining"] or message("key_usage_unlimited")
            quota = usage["quota"] or message("key_usage_unlimited")
            days = str(usage["days"]) if usage["days"] is not None else message("key_usage_" + usage["expiry_state"])
            expiry = usage["expiry"] or message("key_usage_" + usage["expiry_state"])
            if usage["expiry_state"] == "expired":
                expiry += " · " + message("key_usage_expired")
        buttons, links = [], []
        copy_text_button = getattr(telegram_types, "CopyTextButton", None)
        for field, label in (("subscription_url", "key_subscription_label"), ("uri", "key_config_label")):
            link = info.get(field)
            if isinstance(link, str) and link:
                if copy_text_button is not None and len(link) <= 256:
                    buttons.append([InlineKeyboardButton(text=message(label), copy_text=copy_text_button(text=link))])
                else:
                    # Telegram copy buttons accept at most 256 characters.
                    links.append(f"{html.escape(message(label))} <code>{html.escape(link)}</code>")
            else:
                links.append(html.escape(message(label) + " · " + message("key_usage_unavailable")))
        text = html.escape(message("customer_key_usage", plan_name=row["plan"] or "Key", key_id=row["id"],
                                   remaining=remaining, quota=quota, days=days, expiry=expiry))
        await q.message.answer("\n".join([text, *links]), parse_mode="HTML",
                               reply_markup=InlineKeyboardMarkup(inline_keyboard=buttons) if buttons else None)

    await q.answer()
    await edit(q, message("button_my_keys") if visible else message("customer_keys_empty"),
               kb(renewal_pager("my-keys", offset, len(rows) > renewal_store.PAGE_SIZE,
                                [(message("button_home"), "home")])))
    for start in range(0, len(visible), 4):
        batch = visible[start:start + 4]
        readings = await asyncio.gather(*(key_usage.current(user_id, row["kind"], row["id"]) for row in batch))
        for row, usage in zip(batch, readings):
            await present(row, usage)


@dp.callback_query((F.data == 'renew-keys') | F.data.regexp(r'^renew-keys:[0-9]{1,9}$'))
async def choose_renewal_key(q, state):
    if q.message.chat.type != 'private':
        return await q.answer(message("private_chat_required"), show_alert=True)
    offset = int(q.data.partition(':')[2] or 0)
    await state.clear()
    keys = await asyncio.to_thread(renewal_store.customer_keys, q.from_user.id, offset)
    if not keys and offset:
        offset = 0
        keys = await asyncio.to_thread(renewal_store.customer_keys, q.from_user.id, offset)
    await q.answer()
    if not keys:
        return await edit(q, message("bot_choose_renewal_key"), main_kb(q.from_user.id))
    size = renewal_store.PAGE_SIZE
    buttons = [[(message("button_renewal_paid_key" if row["kind"] == "o" else "button_renewal_free_key",
                        key_id=row["id"], plan_name=(row["plan"] or message("vpn_name_fallback"))[:30]),
                 f'renew-key:{row["kind"]}:{row["id"]}')] for row in keys[:size]]
    buttons += renewal_pager('renew-keys', offset, len(keys) > size, [(message("button_home"), 'home')])
    await edit(q, message("bot_choose_renewal_key_2"), kb(buttons))


def renewal_plan_text(plan):
    return message("renewal_plan_terms", plan_name=plan["name"], quota=f'{plan["quota_gb"]} GB',
                   days=plan["validity_days"], amount=money(plan["price_mmk"]))


async def show_renewal_plans(q, state, offset):
    await state.set_state(Flow.renewal_plan)
    plans = await asyncio.to_thread(shop.catalog_page, 'buy', offset)
    if not plans and offset:
        offset = 0
        plans = await asyncio.to_thread(shop.catalog_page, 'buy', offset)
    back = [(message("button_key_list"), 'renew-keys')]
    await q.answer()
    if not plans:
        return await edit(q, message("plans_unavailable"), kb([back]))
    size = renewal_store.PAGE_SIZE
    visible = plans[:size]
    buttons = [[(message("button_numbered_plan", number=index, plan_name=row["name"][:40]), f'renew-plan:{row["id"]}')]
                for index, row in enumerate(visible, offset + 1)]
    buttons += renewal_pager('renew-plans', offset, len(plans) > size, back)
    text = '\n\n'.join(message("numbered_entry", number=index, details=renewal_plan_text(row))
                       for index, row in enumerate(visible, offset + 1))
    await edit(q, message("renewal_plan_list", plans=text), kb(buttons))


@dp.callback_query(F.data.regexp(r'^renew-key:[of]:[0-9]{1,19}$'))
async def select_renewal_key(q, state):
    if q.message.chat.type != 'private':
        return await q.answer(message("private_chat_required"), show_alert=True)
    _, kind, raw_id = q.data.split(':')
    key_id = int(raw_id)
    key = (await asyncio.to_thread(renewal_store.customer_key, q.from_user.id, kind, key_id)
           if 0 < key_id <= shop.MAX_SQLITE_INTEGER else None)
    if key is None:
        return await q.answer(message("bot_select_renewal_key"), show_alert=True)
    await state.clear()
    await state.update_data(renew_kind=kind, renew_key=key_id)
    await show_renewal_plans(q, state, 0)


@dp.callback_query(F.data.regexp(r'^renew-plans:[0-9]{1,9}$'))
async def page_renewal_plans(q, state):
    if (q.message.chat.type != 'private' or
            await state.get_state() not in (Flow.renewal_plan.state, Flow.renewal_confirm.state)):
        return await q.answer(message("selection_expired"), show_alert=True)
    await show_renewal_plans(q, state, int(q.data.split(':')[1]))


@dp.callback_query(F.data.regexp(r'^renew-plan:[0-9]{1,19}$'))
async def select_renewal_plan(q, state):
    if q.message.chat.type != 'private' or await state.get_state() != Flow.renewal_plan.state:
        return await q.answer(message("selection_expired"), show_alert=True)
    plan_id = int(q.data.split(':')[1])
    plan = await asyncio.to_thread(shop.plan_quote, plan_id) if 0 < plan_id <= shop.MAX_SQLITE_INTEGER else None
    if plan is None:
        return await q.answer(message("bot_select_renewal_plan"), show_alert=True)
    token = token_urlsafe(16)
    await state.update_data(renew_quote=plan, renew_token=token)
    await state.set_state(Flow.renewal_confirm)
    await q.answer()
    await edit(q, message("renewal_confirm", plan=renewal_plan_text(plan)),
               kb([[(message("button_confirm_renewal"), f'renew-confirm:{token}')],
                   [(message("button_plan_list"), 'renew-plans:0'), (message("button_cancel"), 'shop-cancel')]]))


@dp.callback_query(F.data.startswith('renew-confirm:'))
async def request_key_renewal(q, state):
    if q.message.chat.type != 'private' or await state.get_state() != Flow.renewal_confirm.state:
        return await q.answer(message("selection_expired"), show_alert=True)
    draft = await state.get_data()
    if q.data.partition(':')[2] != draft.get('renew_token'):
        return await q.answer(message("selection_expired"), show_alert=True)
    try:
        renewal_id, created = await asyncio.to_thread(renewal_store.request_renewal, q.from_user.id,
                                                      draft['renew_kind'], draft['renew_key'], draft['renew_quote'])
    except ValueError:
        await state.clear()
        await q.answer()
        return await edit(q, message("bot_request_key_renewal"),
                          kb([[(message("button_key_list"), 'renew-keys')]]))
    await state.clear()
    await q.answer()
    notice = message("renewal_request" if created else "renewal_request_pending", renewal_id=renewal_id)
    await edit(q, notice, main_kb(q.from_user.id))


@dp.callback_query(F.data=='myorders')
async def my_orders(q):
    with db() as c: rs=c.execute('SELECT * FROM orders WHERE user_id=? ORDER BY id DESC LIMIT 10',(q.from_user.id,)).fetchall()
    await q.answer()
    if not rs: return await edit(q,message("bot_my_orders"),kb([[(message("button_shop"),'buy')],[(message("button_home"),'home')]]))
    details = "\n".join(order_history_entry(r, "customer_order_history_entry") for r in rs)
    await edit(q, message("order_history", details=details), kb([[(message("button_home"),'home')]]))
@dp.callback_query(F.data=='help')
async def help_user(q): await q.answer(); await edit(q,message("bot_help_user"),kb([[(message("button_home"),'home')]]))
@dp.message(Command('reply'))
async def reply(m):
    actor = telegram_admin(m.from_user.id)
    if not allows(actor, "support"): return
    p=m.text.split(maxsplit=2)
    if len(p)<3: return await m.answer(message("bot_reply"))
    try:
        customer_id = int(p[1])
        if not 0 < customer_id < 2**63:
            raise ValueError
        body = support_service.outgoing_text(p[2])
        nonce = f'telegram:{m.chat.id}:{m.message_id}'
        row, created = await asyncio.to_thread(support_store.reserve_reply, customer_id, body, actor, nonce)
        if not created:
            delivery = row['delivery']
        else:
            current = telegram_admin(m.from_user.id)
            if not allows(current, 'support') or current['id'] != actor['id']:
                await asyncio.to_thread(support_store.finish_reply, row, 'failed')
                return
            delivery = await support_service.deliver_reply(bot, row)
        if delivery == 'sent':
            await m.answer(message("bot_reply_2"))
        else:
            await m.answer(message("bot_reply_3"))
    except (ValueError, sqlite3.Error):
        await m.answer(message("bot_reply_4"))
async def redeem_customer_code(m,raw_code):
    code=str(raw_code or '').strip().upper()
    with db() as c:
        row=c.execute('''SELECT r.code,r.admin_id,r.free_key_id,r.used_by,f.* FROM redeem_codes r
            JOIN free_keys f ON f.id=r.free_key_id
            WHERE r.code=? AND r.used_by IS NULL AND f.deleted_at IS NULL AND f.client_info IS NULL''',(code,)).fetchone()
    if not row: await m.answer(message("bot_redeem_customer_code")); return True
    if not row['panel_id'] or not row['inbound_id']:
        await m.answer(message("bot_redeem_customer_code_2")); return True
    with db() as c:
        claimed=c.execute('UPDATE redeem_codes SET used_by=?,used_at=? WHERE code=? AND used_by IS NULL',(m.from_user.id,now(),code)).rowcount
    if claimed!=1:
        await m.answer(message("bot_redeem_customer_code_3")); return True
    try:
        touch(m.from_user.id,m.from_user.full_name,m.from_user.username,m.from_user.first_name,m.from_user.last_name)
        panel=panel_by_id(row['panel_id'])
        info=await provision(panel,row['inbound_id'],m.from_user.id,row['plan'],row['months'] or 0,row['devices'] or 1,f'free{row["free_key_id"]}',True,duration_days=row['duration_days'])
        with db() as c:
            c.execute('''UPDATE free_keys SET user_id=?,client_info=?,connection_notified=0,first_connected_at=NULL,expiry_reminder_sent=0,expiry_reminder_at=?
                WHERE id=? AND client_info IS NULL AND deleted_at IS NULL''',(m.from_user.id,json.dumps(info,ensure_ascii=False),None,row['free_key_id']))
        await send_client(m.from_user.id,info,row['free_key_id'])
        for aid in admin_recipients("keys"):
            try: await bot.send_message(aid,message("redeem_admin", redeem_code=code, customer_name=m.from_user.full_name,
                    customer_id=m.from_user.id, key_id=row["free_key_id"]))
            except Exception as e: log.warning('Could not notify Admin about redeemed code %s: %s',code,e)
    except Exception as e:
        with db() as c: c.execute('UPDATE redeem_codes SET used_by=NULL,used_at=NULL WHERE code=? AND used_by=?',(code,m.from_user.id))
        await m.answer(message("redeem_error", error=telegram_error(e)))
    return True

@dp.message(F.text)
async def customer_text(m):
    if admin(m.from_user.id): return
    with db() as c: is_code=c.execute('SELECT 1 FROM redeem_codes WHERE code=? AND used_by IS NULL',(m.text.strip().upper(),)).fetchone()
    if is_code: return await redeem_customer_code(m,m.text)
    touch(m.from_user.id,m.from_user.full_name,m.from_user.username,m.from_user.first_name,m.from_user.last_name)
    if await support_service.capture_message(m, 'text'):
        await notify_shop_admins(bot.send_message, message("admin_support_text", customer_name=m.from_user.full_name,
                    username=m.from_user.username or "-", customer_id=m.from_user.id, text=m.text), permission="support")
    await m.answer(message("support_text_ack"))


async def notify_admins_with_copy(m, text):
    for aid in admin_recipients("support"):
        try:
            await bot.send_message(aid, text)
            if admin(aid, "support"):
                await bot.copy_message(aid, m.chat.id, m.message_id)
        except Exception:
            log.warning('Could not forward a customer message to Telegram admin %s', aid)


@dp.message(F.photo|F.document|F.video|F.voice)
async def customer_media(m):
    if admin(m.from_user.id): return
    touch(m.from_user.id,m.from_user.full_name,m.from_user.username,m.from_user.first_name,m.from_user.last_name)
    kind = next(kind for kind in support_store.MEDIA_TYPES if getattr(m, kind, None))
    if await support_service.capture_message(m, kind):
        await notify_admins_with_copy(m, message("admin_support_media", customer_name=m.from_user.full_name,
                    customer_id=m.from_user.id, caption=m.caption or ""))
    await m.answer(message("support_media_ack"))


@dp.message()
async def customer_other_message(m):
    if admin(m.from_user.id): return
    touch(m.from_user.id,m.from_user.full_name,m.from_user.username,m.from_user.first_name,m.from_user.last_name)
    await notify_admins_with_copy(m, message("admin_support_other", customer_name=m.from_user.full_name,
                    customer_id=m.from_user.id))
    await m.answer(message("support_media_ack"))


async def check_first_connections():
    pending_by_panel={}
    with db() as c:
        orders=c.execute('''SELECT id,user_id,plan,months,devices,panel_id,inbound_id,client_info,connection_notified,plan_id
            FROM orders WHERE status="completed" AND deleted_at IS NULL AND key_enabled=1
            AND client_info IS NOT NULL AND connection_notified=0''').fetchall()
        free_keys=c.execute('''SELECT id,admin_id,user_id,plan,months,devices,panel_id,inbound_id,client_info,connection_notified
            FROM free_keys WHERE deleted_at IS NULL AND key_enabled=1
            AND client_info IS NOT NULL AND connection_notified=0''').fetchall()
    for kind,rows in (('o',orders),('f',free_keys)):
        for row in rows:
            try:
                info=json.loads(row['client_info'] or '{}'); email=str(info.get('email') or '')
                pid=int(row['panel_id'])
            except (TypeError,ValueError,json.JSONDecodeError):
                log.warning('Skipping malformed key record kind=%s id=%s',kind,row['id']); continue
            if not email: continue
            pending_by_panel.setdefault(pid,[]).append({'kind':kind,'row':row,'info':info,'email':email})
    for pid,items in pending_by_panel.items():
        try:
            panel=panel_by_id(pid)
            async with await client_panel(panel) as api:
                online=await api.online_clients()
                # HWID is read as evidence/metadata for the same client. The
                # online heartbeat remains the notification gate, so importing
                # a subscription alone cannot create a false connection event.
                for item in items:
                    if item['email'] in online:
                        try: item['hwid']=await api.hwid_status(item['email'])
                        except Exception as e:
                            log.warning('HWID status unavailable for %s on panel %s: %s',item['email'],pid,e)
                            item['hwid']={'count':None,'limit':None,'available':False}
        except Exception as e:
            log.warning('First-connection check failed for panel %s: %s',pid,e); continue
        for item in items:
            if item['email'] not in online: continue
            row=item['row']; kind=item['kind']; table='orders' if kind=='o' else 'free_keys'; stamp=now()
            with db() as c:
                changed=c.execute(f'''UPDATE {table} SET connection_notified=1,first_connected_at=?
                    WHERE id=? AND connection_notified=0 AND deleted_at IS NULL''',(stamp,row['id'])).rowcount
                if changed==1:
                    if kind=='o':
                        customer_id=int(row['user_id']); creator=None
                        user=c.execute('SELECT name,username FROM users WHERE id=?',(customer_id,)).fetchone()
                        customer_name=user['name'] if user else None; username=user['username'] if user else None
                    else:
                        customer_id=None; customer_name=None; username=None; creator=int(row['admin_id'] or 0) or None
                    hwid=item.get('hwid') or {}
                    c.execute('''INSERT INTO connection_events(key_type,key_id,customer_id,customer_name,username,issuer_admin_id,plan,panel_name,inbound,client_email,client_app,hwid_count,hwid_limit,event_type,connected_at)
                        VALUES(?,?,?,?,?,?,?,?,?,?,NULL,?,?, 'first_connection',?)''',(
                        'paid' if kind=='o' else 'free',int(row['id']),customer_id,customer_name,username,creator,
                        str(row['plan'] or ''),str(item['info'].get('panel_name') or ''),str(item['info'].get('inbound') or ''),item['email'],
                        hwid.get('count'),hwid.get('limit'),stamp))
            if changed!=1: continue
            info=item['info']; plan=row['plan'] if kind == 'o' and row['plan_id'] is not None else region_name(row['plan'])
            plan = plan or message("vpn_name_fallback")
            hwid=item.get('hwid') or {}; hwid_count=hwid.get('count'); hwid_limit=hwid.get('limit')
            hwid_text=(message("hwid_count_limit", count=hwid_count, limit=hwid_limit) if hwid_count is not None and hwid_limit not in (None,0) else (message("hwid_count", count=hwid_count) if hwid_count is not None else message("value_unavailable")))
            when=datetime.now(timezone.utc).strftime('%Y-%m-%d %H:%M UTC')
            if kind=='o':
                uid=int(row['user_id']); order_id=int(row['id'])
                user_label = customer_name or message("customer_name_unknown")
                if username:
                    user_label = message("customer_name_with_username", customer_name=user_label, username=username)
                customer_text = message("key_customer_connected", order_id=order_id, plan_name=plan,
                                        inbound=info.get("inbound", "-"), timestamp=when, devices=hwid_text)
                admin_text = message("key_admin_connected", order_id=order_id, plan_name=plan, customer_name=user_label,
                                     customer_id=uid, panel_name=info.get("panel_name", "-"),
                                     inbound=info.get("inbound", "-"), timestamp=when, devices=hwid_text)
                try: await bot.send_message(uid,customer_text)
                except Exception as e: log.warning('Could not send first-connection message to customer %s: %s',uid,e)
                for aid in admin_recipients("monitoring"):
                    if aid==uid: continue
                    try: await bot.send_message(aid,admin_text)
                    except Exception as e: log.warning('Could not notify Admin %s about order %s connection: %s',aid,order_id,e)
            else:
                free_id=int(row['id'])
                admin_text = message("free_key_admin_connected", key_id=free_id, plan_name=plan,
                                     panel_name=info.get("panel_name", "-"), inbound=info.get("inbound", "-"),
                                     timestamp=when, devices=hwid_text)
                for aid in admin_recipients("monitoring"):
                    try: await bot.send_message(aid,admin_text)
                    except Exception as e: log.warning('Could not notify Admin %s about Free key %s connection: %s',aid,free_id,e)

async def check_expiry_reminders(now_ms=None):
    current_ms=int(now_ms if now_ms is not None else datetime.now(timezone.utc).timestamp()*1000)
    cutoff_ms=current_ms+48*60*60*1000; candidates=[]
    with db() as c:
        orders=c.execute('''SELECT id,user_id,plan,client_info,plan_id FROM orders WHERE status="completed"
            AND deleted_at IS NULL AND key_enabled=1 AND client_info IS NOT NULL AND expiry_reminder_sent=0''').fetchall()
        free_keys=c.execute('''SELECT id,admin_id,plan,client_info FROM free_keys WHERE deleted_at IS NULL
            AND key_enabled=1 AND client_info IS NOT NULL AND expiry_reminder_sent=0''').fetchall()
    for kind,rows in (('o',orders),('f',free_keys)):
        for row in rows:
            table='orders' if kind=='o' else 'free_keys'
            try:
                info=json.loads(row['client_info'] or '{}')
                if not isinstance(info,dict): raise ValueError('client_info is not an object')
                expires_ms=int(info.get('expiry_ms') or 0)
            except (TypeError,ValueError,json.JSONDecodeError):
                log.warning('Invalid expiry metadata for key kind=%s id=%s',kind,row['id']); expires_ms=0
            if not expires_ms or expires_ms<=current_ms:
                with db() as c: c.execute(f'UPDATE {table} SET expiry_reminder_sent=1 WHERE id=? AND expiry_reminder_sent=0',(row['id'],))
                continue
            if expires_ms<=cutoff_ms: candidates.append((kind,table,row,info,expires_ms))
    sent_count=0
    for kind,table,row,info,expires_ms in candidates:
        stamp=now()
        with db() as c:
            claimed=c.execute(f'''UPDATE {table} SET expiry_reminder_sent=1,expiry_reminder_at=?
                WHERE id=? AND expiry_reminder_sent=0 AND deleted_at IS NULL''',(stamp,row['id'])).rowcount
        if claimed!=1: continue
        remaining_hours=max(1,(expires_ms-current_ms+3_599_999)//3_600_000)
        expiry_text=datetime.fromtimestamp(expires_ms/1000,timezone.utc).strftime('%Y-%m-%d %H:%M UTC')
        plan=row['plan'] if kind == 'o' and row['plan_id'] is not None else region_name(row['plan'])
        plan = plan or message("vpn_name_fallback")
        if kind=='o':
            uid=int(row['user_id'])
            text = message("expiry_customer", plan_name=plan, hours=remaining_hours, expiry=expiry_text)
            try: await bot.send_message(uid,text)
            except Exception as e: log.warning('Could not send expiry reminder to customer %s for order %s: %s',uid,row['id'],e)
        else:
            creator=int(row['admin_id'] or 0)
            if creator and admin(creator):
                text = message("expiry_free_admin", key_id=row["id"], plan_name=plan, hours=remaining_hours,
                               expiry=expiry_text)
                try: await bot.send_message(creator,text)
                except Exception as e: log.warning('Could not send Free-key expiry reminder to Admin %s for key %s: %s',creator,row['id'],e)
        sent_count+=1
    return sent_count

async def connection_monitor():
    while True:
        try: await check_first_connections()
        except Exception: log.exception('First-connection monitor cycle failed')
        await asyncio.sleep(20)

async def expiry_reminder_monitor():
    while True:
        try: await check_expiry_reminders()
        except Exception: log.exception('Expiry reminder monitor cycle failed')
        await asyncio.sleep(15*60)

async def renewal_receipt_monitor():
    while True:
        try:
            await renewal_service.send_receipts(bot)
        except Exception:
            log.warning("Could not process outstanding renewal receipts.")
        await asyncio.sleep(30)


async def main():
    with live_data_lock():
        init_db()
        monitors = [
            asyncio.create_task(connection_monitor(), name='vpn-first-connection-monitor'),
            asyncio.create_task(expiry_reminder_monitor(), name='vpn-expiry-reminder-monitor'),
            asyncio.create_task(renewal_receipt_monitor(), name='vpn-renewal-receipts'),
        ]
        log.info('Bot polling started with Telegram permissions from web admin accounts.')
        try: await dp.start_polling(bot)
        finally:
            for monitor in monitors: monitor.cancel()
            for monitor in monitors:
                try: await monitor
                except asyncio.CancelledError: pass


if __name__ == '__main__':
    asyncio.run(main())
