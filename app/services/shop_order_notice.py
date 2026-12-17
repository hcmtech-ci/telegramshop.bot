"""Send the existing order approval notification from both customer entry points."""

import logging

from aiogram.types import InlineKeyboardButton, InlineKeyboardMarkup

from app.database.admin_accounts import telegram_admin, telegram_admin_ids
from app.services.message_templates import message
from app.services.permissions import allows


def plan_terms(plan):
    return message("order_summary", plan_name=plan["name"], quota=f'{plan["quota_gb"]} GB',
                   days=plan["validity_days"], amount=money(plan["price_mmk"]), devices=plan["device_limit"])


def money(amount):
    return message("mmk_value", number=f"{int(amount):,}")


def order_payment(plan, admin_free):
    return message("order_admin_free") if admin_free else message("order_payment", amount=money(plan["price_mmk"]))


async def notify_order(bot, order_id, customer_name, customer_id, plan, payment):
    text = message("admin_order", order_id=order_id, customer_name=customer_name, customer_id=customer_id,
                   plan=plan_terms(plan), payment=payment)
    keyboard = InlineKeyboardMarkup(inline_keyboard=[[InlineKeyboardButton(
        text=message("button_provision_key"), callback_data=f"order:{order_id}")]])
    for admin_id in telegram_admin_ids():
        if allows(telegram_admin(admin_id), "keys"):
            try:
                await bot.send_message(admin_id, text, reply_markup=keyboard)
            except Exception:
                logging.getLogger("shopbot").warning("Shop notification could not be sent to Telegram admin %s", admin_id)
