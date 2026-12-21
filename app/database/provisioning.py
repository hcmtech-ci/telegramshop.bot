"""Reserve panel client identities before sending a provisioning request."""

from contextlib import closing
import json
import uuid

from app.database.connection import connect
from app.integrations.xui.client import XUIError


EMAIL_LIMIT = 64
PREFIX = "provisioning.client."


def reserve_client(panel_id, inbound_id, user_id, reference, occupied, legacy=None, display_name=None):
    key = PREFIX + reference
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        saved = db.execute("SELECT value FROM settings WHERE key = ?", (key,)).fetchone()
        if saved:
            identity = json.loads(saved["value"])
            if (identity["panel_id"], identity["inbound_id"], identity["user_id"]) != (panel_id, inbound_id, user_id):
                raise XUIError("This key already has a provisioning target or customer.")
            return identity["email"], identity["uuid"]

        if legacy is not None:
            email, credential = legacy
        else:
            person = db.execute("SELECT name, first_name, last_name FROM users WHERE id = ?", (user_id,)).fetchone()
            name = person["name"] if person else None
            if display_name is not None:
                name = display_name
            elif name == "Customer" and not (person["first_name"] or person["last_name"]):
                name = None  # Wallet adjustments can create a placeholder before the first bot interaction.
            base = "-".join((name or "").split()) or f"TG-{user_id}"
            taken = {address.casefold() for address in occupied}
            for row in db.execute("SELECT value FROM settings WHERE key GLOB ?", (PREFIX + "*",)):
                candidate = json.loads(row["value"])
                if candidate["panel_id"] == panel_id:
                    taken.add(candidate["email"].casefold())
            number = 1
            email = base[:EMAIL_LIMIT]
            while email.casefold() in taken:
                number += 1
                suffix = f"-{number}"
                email = base[:EMAIL_LIMIT - len(suffix)] + suffix
            credential = str(uuid.uuid4())
        db.execute("INSERT INTO settings (key, value) VALUES (?, ?)", (key, json.dumps({
            "panel_id": panel_id, "inbound_id": inbound_id, "user_id": user_id,
            "email": email, "uuid": credential,
        })))
        return email, credential
