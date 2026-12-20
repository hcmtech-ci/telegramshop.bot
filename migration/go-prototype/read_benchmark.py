"""Read the same synthetic wallet row used by BenchmarkPythonSchemaWallet."""
from contextlib import closing
import os
from pathlib import Path
import sqlite3
from statistics import median
from time import perf_counter

path = Path(os.environ["SHOP_PHASE_B_DIR"]).resolve() / "shop.sqlite3"
query = "SELECT balance FROM users WHERE id=41"
with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
    for _ in range(1000):
        assert db.execute(query).fetchone()[0] == 6000
    times = []
    for _ in range(5):
        start = perf_counter()
        for _ in range(1000):
            db.execute(query).fetchone()
        times.append((perf_counter() - start) * 1e6 / 1000)
print(f"Python actual-schema wallet read: {median(times):.2f} us/op (median of five runs)")
