"""Shared permission names and policy for web and Telegram administrators."""

PERMISSIONS = {
    "customers": "ဖောက်သည်များ", "payments": "ငွေပေးချေမှု အတည်ပြုရန်",
    "wallet": "Wallet လက်ကျန် ပြင်ရန်", "keys": "Key ဖန်တီးရန်", "renewals": "သက်တမ်းတိုးမှု",
    "manual_keys": "Key ကိုယ်တိုင် ထုတ်ပေးရန်", "plans": "ပလန်များ", "kbzpay": "KBZPay",
    "panels": "Panel နှင့် Inbound များ", "support": "အကူအညီ Inbox",
    "broadcast": "ကြေညာချက် ပေးပို့ရန်", "templates": "စာတိုပုံစံများ",
    "monitoring": "စောင့်ကြည့်မှုနှင့် မှတ်တမ်း",
}

ACCOUNT_SECURITY = """
    EXISTS (SELECT 1 FROM account_factors f WHERE f.account_id = a.id) AS has_totp,
    (a.role = 'admin' AND EXISTS (
        SELECT 1 FROM admin_security_policy WHERE id = 1 AND require_admin_totp = 1
    )) AS totp_required,
    (SELECT group_concat(permission, ',') FROM admin_denied_permissions p
     WHERE p.account_id = a.id) AS denied_permissions
"""


def allows(account, permission):
    if account is None or permission not in (*PERMISSIONS, "admin", "owner"):
        return False
    if account["role"] == "owner":
        return True
    if account["role"] != "admin" or permission == "owner":
        return False
    if account["totp_required"] and not account["has_totp"]:
        return False
    if permission == "admin":
        return True
    return permission not in (account["denied_permissions"] or "").split(",")


def web_permission(request):
    root, _, tail = request.path.lstrip("/").partition("/")
    if root in ("security", "sessions", "logout", ""):
        return None
    if root in ("accounts", "branding", "restore", "backups", "updates"):
        return "owner"
    if root == "customers":
        return "manual_keys" if tail.split("/")[0] in ("issue", "issues") else "customers"
    if root == "panels":
        return "owner" if "monitoring" in tail.split("/") else "panels"
    return {"overview": "panels", "kbzpay": "kbzpay", "plans": "plans", "renewals": "renewals",
            "support": "support", "message-templates": "templates"}.get(root, "owner")
