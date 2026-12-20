"""Application configuration loaded from the project .env file."""
import os
from pathlib import Path

from app.config.database import DB_PATH, PROJECT_ROOT

TOKEN = os.getenv('BOT_TOKEN', '').strip()
if not TOKEN:
    raise RuntimeError('BOT_TOKEN မရှိပါ။ .env ထဲထည့်ပါ။')

FERNET_KEY = os.getenv('FERNET_KEY', '').strip()
if not FERNET_KEY:
    raise RuntimeError('FERNET_KEY မရှိပါ။ .env ထဲထည့်ပါ။')

PROJECT_FILES_DIR = Path(os.getenv('PROJECT_FILES_DIR', str(PROJECT_ROOT))).expanduser().resolve()
