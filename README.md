# telegramshop.bot
Telegram bot က ပြန်ရောင်းတဲ့သူတွေပေါ်ရည်ရွယ်ပြီ ဖန်တီးထားတာပါ။

The Telegram customer bot supports VPN orders, balances, top-up review, redeem codes, and 3x-UI provisioning. Telegram admins can manage customers, orders, and panels. The bot reads enabled plans and KBZPay accounts from the shop database. Configure them in the Admin Web App.

## Ubuntu/Debian VPS မှာ ထည့်သွင်းပြီး run နည်း

### ၁။ DNS နဲ့ firewall ပြင်ဆင်ပါ

Ubuntu သို့မဟုတ် Debian VPS အသစ်နဲ့ ကိုယ်ပိုင် domain တစ်ခု လိုပါတယ်။ ဥပမာ domain က `example.com` ဆိုရင် `admin.example.com` နဲ့ `mini.example.com` အတွက် **A record** နှစ်ခုကို VPS ရဲ့ public IPv4 ဆီ ညွှန်ပါ။ VPS မှာ public IPv6 အသုံးပြုနိုင်မှ **AAAA record** ထည့်ပါ။ DNS proxy သုံးထားရင် certificate ထုတ်ချိန်မှာ **DNS only** ထားပါ။

VPS provider firewall နဲ့ VPS firewall နှစ်ခုစလုံးမှာ အဝင် TCP **80** (Let’s Encrypt အတည်ပြုခြင်းနဲ့ HTTPS redirect) နဲ့ **443** (HTTPS) ကို ဖွင့်ပါ။ App ရဲ့ TCP **8080** ကို အပြင်ကနေ ဝင်လို့ရအောင် ဖွင့်ပေးဖို့ မလိုပါ။

### ၂။ Repo တစ်ခုလုံး clone လုပ်ပြီး installer run ပါ

VPS terminal မှာ အောက်က command တွေကို အစဉ်လိုက် run ပါ။ `git` မရှိသေးရင် `sudo apt update` ပြီး `sudo apt install -y git` နဲ့ အရင်ထည့်ပါ။

```bash
git clone https://github.com/hcmtech-ci/telegramshop.bot.git
cd telegramshop.bot
sudo bash install.sh
```

Clone လုပ်ပြီးသားဆိုရင် repo folder ထဲဝင်ပြီး `sudo bash install.sh` ကို run ပါ။ GitHub ရဲ့ `blob` လင့်ခ်က ဖိုင်ကြည့်ရန် ဖြစ်ပါတယ်။ Installer က `app/`၊ `scripts/` နဲ့ `deploy/` ထဲက ဖိုင်တွေ သုံးတာကြောင့် `install.sh` တစ်ဖိုင်တည်း download လုပ်တာ၊ `bash <(curl ...)` နဲ့ run တာကို မသုံးပါနဲ့။

Installer မှာ base domain (ဥပမာ `example.com`) ထည့်ပြီး ပေါ်လာတဲ့ hostname နှစ်ခုနဲ့ port **80** ကို အတည်ပြုပါ။ Let’s Encrypt အတွက် ဆက်သွယ်ရန် email၊ bot token၊ bot ရဲ့ public username (`@` မပါဘဲ)၊ Owner username၊ password နဲ့ Owner ရဲ့ ကိန်းဂဏန်း Telegram ID ကို ဖြည့်ပါ။

- **Fresh installation** ကို VPS အသစ်မှာ ဒေတာအလွတ်နဲ့ စတင်ဖို့ ရွေးပါ။ Installer ထုတ်ပေးတဲ့ `FERNET_KEY` နဲ့ `BACKUP_ENCRYPTION_KEY` ကို ကာကွယ်ထားတဲ့ `/opt/telegramshop.bot/.env` ထဲကနေ VPS အပြင်ဘက် လုံခြုံတဲ့နေရာမှာ သိမ်းထားပါ။
- **Prepare for restore** ကို backup ပြန်တင်ဖို့ ရွေးပါ။ မူလ encryption key နှစ်ခုကို သုံးပါ။ Restore မပြီးမချင်း bot ကို မစပါနဲ့။ [Backup ပြန်တင်နည်း](deploy/install.md#restore-onto-a-replacement-vps)

Installer က DNS နဲ့ port တွေကို စစ်ပြီး Nginx မှာ HTTPS certificate ထည့်ပေးပါတယ်။ Certificate မထုတ်နိုင်ရင် ပြထားတဲ့ DNS သို့မဟုတ် firewall ပြဿနာကို ဖြေရှင်းပြီး domain အတူတူနဲ့ ပြန် run ပါ။ [အသေးစိတ် deployment လမ်းညွှန်](deploy/install.md)

### ၃။ Services စပြီး Telegram မှာ ဖွင့်ပါ

**Fresh installation** အောင်မြင်ပြီးမှ အောက်က command ကို run ပါ။ Bot token အတူတူကို VPS အဟောင်းမှာ သုံးနေသေးရင် အဟောင်းက bot ကို အရင်ပိတ်ပါ။

```bash
sudo systemctl enable --now telegramshop-bot.service
```

Owner အကောင့်နဲ့ Telegram bot ကို ဖွင့်ပြီး **Start** တစ်ကြိမ် နှိပ်ပါ။ ပြီးရင် Admin Web App ကို စပါ။

```bash
sudo systemctl enable --now telegramshop-admin.service
sudo systemctl status telegramshop-bot.service telegramshop-admin.service --no-pager
```

Browser မှာ `https://admin.<base-domain>/login` ကို ဖွင့်ပြီး install ချိန်က Owner username နဲ့ password သုံးပါ။ Admin Web App ထဲမှာ လိုအပ်တဲ့ Plan၊ KBZPay အကောင့်နဲ့ Panel တွေကို ထည့်နိုင်ပါတယ်။ Customer က bot ရဲ့ `/start` menu ထဲက **Open Shop** ကိုနှိပ်ပြီး Mini App ဖွင့်နိုင်ပါတယ်။ Telegram ရဲ့ Menu Button သို့မဟုတ် Main Mini App ပါ ထည့်ချင်ရင် `https://mini.<base-domain>/mini` ကို BotFather မှာ ကိုယ်တိုင် register လုပ်ပါ။ [Mini App လမ်းညွှန်](deploy/mini-app.md)

## Admin အကောင့် လုံခြုံရေး

2FA ကို အစမှာ ပိတ်ထားပါသည်။ Owner နှင့် Admin တစ်ဦးစီက လုံခြုံရေး စာမျက်နှာမှ authenticator နှင့် recovery codes သတ်မှတ်နိုင်ပါသည်။ Admin များအတွက် 2FA မဖြစ်မနေ သတ်မှတ်ရန် Owner က ရွေးချယ်နိုင်ပါသည်။ [2FA၊ လုပ်ပိုင်ခွင့်နှင့် SSH ပြန်လည်ရယူနည်း](deploy/account-security.md)

## Docker Compose

Linux၊ Windows (Docker Desktop Linux containers) နဲ့ macOS မှာ Docker Compose သုံးနိုင်ပါတယ်။ ပထမဆုံး setup၊ database နဲ့ encrypted backup သိမ်းထားပုံ၊ HTTPS နဲ့ VPS အဟောင်းက ဒေတာရွှေ့နည်းကို [Docker Compose လမ်းညွှန်](deploy/compose.md) မှာ ကြည့်ပါ။

## Manual setup

Use Python 3.10 or newer. From the repository root on Linux:

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt
cp .env.example .env
chmod 600 .env
.venv/bin/python -c "from cryptography.fernet import Fernet; print(Fernet.generate_key().decode())"
mkdir -p database
```

Set `BOT_TOKEN` to the Telegram bot token and `FERNET_KEY` to the generated key in your local `.env`. Bootstrap the Owner in the Admin Web App before using Telegram admin tools. Keep the original Fernet key if you later move a database with encrypted panel credentials.

```sh
.venv/bin/python -m scripts.migrate_database
.venv/bin/python run.py
```

The initializer sets up the bot and shop settings schema in `database/shop.sqlite3` and the separate web account schema in `database/admin.sqlite3` by default. `run.py` is the main launcher and `bot.py` is the compatibility launcher. The handlers live in `app/legacy_bot.py` and the 3x-UI client lives in `app/integrations/xui/client.py`.

For systemd, adapt `deploy/shopbot.service` to your installation path and service account. The template assumes a `shopbot` account and `/opt/telegramshop.bot`. Give that account read access to the configuration and write access to the database and backup directories. Use one polling instance per bot token.

## Feature status

Encrypted shop and admin snapshots are delivered to the Owner after backup configuration. The Admin Web App provides sign-in, sign-out, a protected dashboard, Owner-only account management, KBZPay settings, and plan management.

The customer Telegram Mini App provides Burmese plan browsing, wallet purchases, KBZPay instructions and QR images, customer keys, order and renewal history, renewal requests, and support history. The bot handles top-up receipts and support submissions. Enable the Mini App on a separate HTTPS hostname. [Telegram Mini App setup](deploy/mini-app.md)

## Admin Web App

1. Set `ADMIN_WEB_ORIGIN` in the local `.env` to the exact HTTPS browser origin, for example `https://admin.example.com`. Point an HTTPS reverse proxy for that host at `127.0.0.1:8080`. Use a dedicated host, preserve the browser's `Origin` header, and apply per-client rate limiting to `POST /login`. The app also limits login attempts per process. Keep the loopback port private and exclude request bodies and cookies from proxy logs.
2. On the first launch, set `OWNER_USERNAME` and `OWNER_TELEGRAM_ID` to your chosen username and numeric Telegram ID. Supply `OWNER_PASSWORD` through a protected process environment. For an interactive Linux launch, use the following commands in Bash from the repository root:

   ```bash
   read -r -s -p 'First Owner password: ' owner_password
   printf '\n'
   OWNER_PASSWORD="$owner_password" .venv/bin/python -m app.admin_web
   unset owner_password
   ```

3. Open `/login` on the HTTPS host. The first launch creates the single Owner; subsequent launches use the stored account. Remove bootstrap credentials from any local startup configuration after creation. Start the web process with `.venv/bin/python -m app.admin_web` on later launches.

The Owner can create Admins, reset passwords, deactivate accounts, and change or clear an Admin account’s Telegram ID. Resets and deactivations revoke existing sessions. Telegram checks the live admin database for active linked Owner and Admin accounts before authorizing commands or sending admin notifications. Legacy `ADMIN_IDS` configuration has no effect. A web account can stay active when its Telegram ID is cleared.

Web credentials and sessions live in `database/admin.sqlite3`, separately from the shop database. Optional `ADMIN_DB_PATH` accepts a separate private `.sqlite3` path. Keep this file and SQLite sidecars out of source control. Run the web process under an account that can read and write that database.

### Support Inbox

Run the database migrations before deploying this version. Existing accounts and their Telegram IDs carry forward. Add any old environment-only administrators as linked web accounts. Backup delivery still uses the active Owner’s Telegram ID.

The **Support Inbox** lists private customer conversations captured after the upgrade. Open a thread to see text and captions, download photo, document, video or voice attachments, and reply through the same Telegram bot. Telegram `/reply` messages are also recorded. Older history is available through the message pager. Order and top-up flows still handle their own messages.

Read and unread status is shared by the team. Claiming a conversation is optional. The claimant or Owner can release it, including after the claimant is deactivated. The inbox records the sender, delivery state, and the audit history for replies and status changes. An unconfirmed Telegram send is shown in the thread and is never automatically repeated.

Attachments are fetched only by authenticated backend requests. The cloud Bot API limits downloads to about 20 MB. Larger attachments can still appear in the history with their metadata. [Telegram Bot API file downloads](https://core.telegram.org/bots/api#getfile)

### Telegram message templates

Open **Message templates** from the Admin Web App dashboard to edit Telegram bot text. Preview uses fixed sample values and does not read customer records. Templates accept plain text and named placeholders such as `{customer_name}`. The editor lists any required placeholders and validates them before saving.

Use **Keyboard labels** to change what buttons say. Labels must fit on one line. The bot assigns the actions and passes the actual IDs, durations, amounts, and other dynamic values separately. Unrecognized upstream failure details are replaced with an editable safe error message.

The bot appends a locked block to key delivery and renewal receipts with the customer name, Panel name, data quota, and expiry date. Other delivery details, including the subscription link on key delivery, also stay in that block. Admins can edit the surrounding text.

The shop database migration seeds Burmese defaults for missing templates and preserves saved edits. The bot uses the Burmese default if a saved template is missing or invalid. Saves record the acting Admin and timestamp in the template’s change history.

### KBZPay and plans

Install the updated requirements and run `.venv/bin/python -m scripts.migrate_database` before opening these pages. Both Owner and Admin accounts can manage KBZPay accounts and plans from the protected dashboard. Lists start empty. QR uploads accept PNG or JPEG up to 1 MiB and 1024 × 1024 pixels. An existing QR can be replaced or removed while editing. Configure the HTTPS proxy to allow multipart requests slightly larger than 1 MiB.

The migration adds `kbzpay_accounts`, `shop_plans`, and `shop_settings_audit` to the shop database selected by `DB_PATH`. Audit records identify the acting web account, change, target record, and timestamp. They omit payment values and images. The migration also adds payment account references and snapshots to top-ups and plan snapshots to orders. Web logins and sessions still use the separate admin database.

The bot shows only enabled plans and KBZPay accounts. Customers confirm a fixed-price plan and pay from their wallet. The order keeps the quoted plan details even if the plan is later edited or removed. A Telegram admin still chooses the panel and inbound. New catalog orders apply the stored quota and validity at provisioning.

To top up, a customer selects an enabled KBZPay account, enters the amount, and sends a proof photo. The Telegram admin reviews the proof and approves or rejects the request. Approval updates the status, wallet and ledger together. If payment instructions change before submission, customers who already transferred funds are directed to contact the admin with their proof.

### Existing key renewals

Customers can choose **Key renewal** from the Telegram bot menu, select an existing paid or redeemed key, and request an enabled plan. Run the database migrations before deploying the updated app. Owners and Admins review requests from **Key renewals** on the web dashboard. A plan supplies data, days, and the wallet charge. The original credentials, subscription, panel, inbound, and device settings stay with the key.

Choose whether to add plan data to the current remaining quota or replace the remaining quota with the plan amount. The resulting 3x-UI limit includes bytes already used. An existing unlimited key requires the replace policy. Choose whether to add days to the current future expiry, using now for expired keys, or set a new full duration from now. The preview shows usage, remaining data, the current expiry, and the proposed limits. Approval refreshes live counters and requires a new preview if the key or its base limits changed. The in-place update preserves traffic counters. [3x-UI client update API](https://github.com/MHSanaei/3x-ui/blob/main/docs/content/docs/en/reference/api/clients.mdx)

Approval records a wallet reservation, ledger entry, actor, and the absolute limits in a single shop database transaction. A failure confirmed to have made no panel change can reverse the reservation once. For a timeout, partial response, or other uncertain outcome, use **Reconcile saved renewal** on the request. This reads the same client and retries only the recorded limits when necessary. Keep the original panel address and client available until reconciliation finishes. The request remains incomplete while the update or its read-back cannot be confirmed. The bot queues a Telegram receipt after completion.

### 3x-UI panels and inbound overview

Run the migration before managing panels. Owner and Admin accounts can add, edit, enable, disable, or remove local panel configurations from **Manage panels**. Enter the credentialed HTTPS management endpoint without credentials in the URL itself, and enter the customer-facing VPN host in its own field. For older entries that used the management hostname implicitly, the edit form fills that hostname into the customer host field. Editing the management URL leaves the customer host and stored key links intact.

**Test connection** authenticates and retrieves inbounds without saving. Adding a panel or changing its credentials requires a successful check before the update is written. Changing the URL or username also requires entering the password explicitly. The web process must use the same `FERNET_KEY` as the bot. Passwords are encrypted in the existing `panels` table. Panel changes add actor, action, panel ID, and time to `panel_change_audit` in the shop database.

**Inbound overview** can display every panel or one selected panel. It queries 3x-UI for live data and distinguishes active keys from currently online client identities. Counts are unavailable when the panel data is insufficient or an online identity is shared across inbounds. Removing a panel deletes the local configuration and leaves remote clients and historical orders intact.

### Host monitoring and Owner alerts

For each VPS, follow the [host monitoring agent installation guide](deploy/host-monitoring.md). The Owner configures the saved endpoint in **Manage panels → Host monitoring**. The web process must have the existing `FERNET_KEY` and access to the agent over verified HTTPS. The migration adds `panel_monitoring` and `panel_monitor_cooldowns` to the shop database. It leaves panel credentials and VPN host settings in their existing fields.

**Inbound overview** fetches host readings directly from the saved agents for the displayed panels. A missing, unreachable, or more than 25 seconds old reading is unavailable. Each displayed reading includes its collection time. Reload the Overview to fetch a new reading.

Owner alerts are opt-in per panel. Defaults are 90% each for CPU, RAM, and root disk, with a 30-minute cooldown per panel and condition. Enabled panels with alerts turned on are checked by the Admin Web App process. It alerts when a threshold is met, unavailable or stale readings, failed 3x-UI management checks, and reported 3x-UI or Xray service outages. A condition that remains active can alert again after its cooldown. The Owner must start a chat with the Telegram bot and the web process must have `BOT_TOKEN`. No Telegram alerts are sent during setup until the Owner enables them.

### Encrypted backups and offline restore

See the [backup and recovery guide](deploy/backups-and-restore.md) for key setup, Telegram retention, and the Owner restore procedure. Backups contain the SQLite snapshots of both app databases, including QR images stored in SQLite. The original Telegram project-file export has been retired.
