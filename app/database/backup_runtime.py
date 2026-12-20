"""Application data paths and process coordination for offline restore."""

from contextlib import closing, contextmanager
import os
from pathlib import Path
import sqlite3
import tempfile

from app.config.database import DB_PATH, PROJECT_ROOT
from app.database.admin_accounts import separate_admin_path


PENDING_RESTORE = "restore.pending.backup.enc"


class BackupError(ValueError):
    pass


def data_paths():
    return {"shop.sqlite3": Path(DB_PATH).resolve(), "admin.sqlite3": separate_admin_path()}


def backup_directory():
    path = Path(os.getenv("BACKUP_DIR") or PROJECT_ROOT / "backups").expanduser().resolve()
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    if os.name == "posix" and path.stat().st_mode & 0o077:
        raise BackupError("The backup directory must be private (mode 0700).")
    return path


def private_connection(path, **kwargs):
    try:
        fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        pass
    else:
        os.close(fd)
    return sqlite3.connect(path, **kwargs)


@contextmanager
def local_lock(path, exclusive=False):
    # SQLite rollback-mode locking works across both app processes and on Windows.
    with closing(private_connection(path, timeout=2, isolation_level=None)) as db:
        try:
            if path.stat().st_size == 0:
                db.execute("CREATE TABLE IF NOT EXISTS guard (id INTEGER PRIMARY KEY)")
            db.execute("BEGIN EXCLUSIVE" if exclusive else "BEGIN")
            db.execute("SELECT count(*) FROM guard").fetchone()
        except sqlite3.OperationalError:
            raise BackupError("The application data or backup operation is in use.") from None
        try:
            yield
        finally:
            db.rollback()


def live_data_lock(exclusive=False):
    path = data_paths()["shop.sqlite3"].parent
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    return guarded_runtime(path, exclusive)


@contextmanager
def guarded_runtime(path, exclusive):
    with local_lock(path / ".shop-runtime.sqlite3", exclusive=exclusive):
        if os.path.lexists(path / ".shop-restore-in-progress"):
            raise BackupError("An interrupted Go restore requires offline recovery before startup.")
        yield


def write_encrypted(path, content):
    temp_path = None
    try:
        with tempfile.NamedTemporaryFile(prefix=".encrypted-", dir=path.parent, delete=False) as temporary:
            temp_path = Path(temporary.name)
            temporary.write(content)
            temporary.flush()
            os.fsync(temporary.fileno())
        os.replace(temp_path, path)
        if os.name == "posix":
            descriptor = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(descriptor)
            finally:
                os.close(descriptor)
    finally:
        if temp_path is not None:
            temp_path.unlink(missing_ok=True)
