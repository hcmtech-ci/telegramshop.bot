#!/usr/bin/env python3
"""Read-only Linux host metrics served to one authenticated private HTTPS peer."""

from contextlib import suppress
from http.server import BaseHTTPRequestHandler, HTTPServer
import hashlib
import hmac
import ipaddress
import json
import os
from pathlib import Path
import re
import shutil
import socket
import ssl
import subprocess
from threading import Event, Thread
import time


INTERVAL = 5
TOKEN_PATTERN = re.compile(r"[A-Za-z0-9_-]{43}")
HOST_METRICS = None


def proc_text(name):
    return Path("/proc", name).read_text(encoding="ascii")


def cpu_ticks():
    fields = proc_text("stat").splitlines()[0].split()
    if fields[0] != "cpu" or len(fields) < 9:
        raise ValueError("CPU counters unavailable")
    ticks = [int(value) for value in fields[1:9]]
    return sum(ticks), ticks[3] + ticks[4]


def memory_bytes():
    fields = dict(line.split(":", 1) for line in proc_text("meminfo").splitlines())
    total = int(fields["MemTotal"].split()[0]) * 1024
    available = int(fields["MemAvailable"].split()[0]) * 1024
    return {"used": total - available, "total": total}


def network_totals(interface):
    counters = {}
    for line in proc_text("net/dev").splitlines()[2:]:
        name, values = line.split(":", 1)
        name = name.strip()
        if name != "lo" and (not interface or name == interface):
            fields = values.split()
            counters[name] = (int(fields[0]), int(fields[8]))
    return counters or None


def read_value(reader, *args):
    try:
        return reader(*args)
    except (OSError, ValueError, KeyError, IndexError):
        return None


def cpu_percent(previous, current):
    if previous is None or current is None:
        return None
    total = current[0] - previous[0]
    idle = current[1] - previous[1]
    return round(100 * (total - idle) / total, 2) if total > 0 and 0 <= idle <= total else None


def network_rates(previous, current, elapsed):
    if previous is None or current is None or previous.keys() != current.keys() or elapsed <= 0:
        return None
    changes = [(current[name][0] - old[0], current[name][1] - old[1]) for name, old in previous.items()]
    if any(rx < 0 or tx < 0 for rx, tx in changes):
        return None
    return {
        "rx_bytes_per_sec": round(sum(rx for rx, _ in changes) / elapsed, 2),
        "tx_bytes_per_sec": round(sum(tx for _, tx in changes) / elapsed, 2),
    }


def network_counters(current, interface):
    """Kernel counters since interface reset, with an explicit aggregation scope."""
    if not current:
        return None
    rx = sum(value[0] for value in current.values())
    tx = sum(value[1] for value in current.values())
    if not (0 <= rx < 2**64 and 0 <= tx < 2**64):
        return None
    return {"rx_bytes": str(rx), "tx_bytes": str(tx),
            "scope": "interface" if interface else "all-non-loopback"}


def disk_bytes():
    disk = shutil.disk_usage("/")
    return {"used": disk.used, "total": disk.total}


def uptime_seconds():
    return int(float(proc_text("uptime").split()[0]))


def unit_status(unit):
    try:
        result = subprocess.run(
            ["/usr/bin/systemctl", "--no-pager", "show", "--property=LoadState",
             "--property=ActiveState", "--", unit],
            capture_output=True, text=True, timeout=2, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return None
    if result.returncode != 0:
        return None
    fields = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
    if fields.get("LoadState") != "loaded":
        return None
    return {"active": "up", "inactive": "down", "failed": "down"}.get(fields.get("ActiveState"))


def xray_status(unit):
    if unit:
        return unit_status(unit)
    # Integrated 3x-UI installs usually run Xray as a child rather than a separate unit.
    try:
        with os.scandir("/proc") as processes:
            for process in processes:
                if not process.name.isdecimal():
                    continue
                try:
                    proc = Path(process.path)
                    name = (proc / "comm").read_text().strip().lower()
                    if name == "xray" or name.startswith("xray-linux-"):
                        state = (proc / "stat").read_text().rsplit(")", 1)[-1].split()[0]
                        if state not in {"Z", "X", "x"}:
                            return "up"
                except FileNotFoundError:
                    continue
        return "down"
    except (OSError, UnicodeError, IndexError):
        return None


def sample(stop, interface, panel_unit, xray_unit):
    global HOST_METRICS
    previous_cpu = read_value(cpu_ticks)
    previous_net = read_value(network_totals, interface)
    previous_time = time.monotonic()
    while not stop.wait(INTERVAL):
        current_cpu = read_value(cpu_ticks)
        current_net = read_value(network_totals, interface)
        current_time = time.monotonic()
        # Timestamp counter collection, not completion of potentially slow service probes.
        reading = {
            "sampled_at": int(time.time()),
            "cpu_cores": os.cpu_count(),
            "cpu_percent": cpu_percent(previous_cpu, current_cpu),
            "memory": read_value(memory_bytes),
            "disk": read_value(disk_bytes),
            "network": network_rates(previous_net, current_net, current_time - previous_time),
            "network_totals": network_counters(current_net, interface),
            "uptime_seconds": read_value(uptime_seconds),
            "services": {"panel": unit_status(panel_unit), "xray": xray_status(xray_unit)},
        }
        HOST_METRICS = current_time, json.dumps(reading, allow_nan=False).encode("utf-8")
        previous_cpu, previous_net, previous_time = current_cpu, current_net, current_time


class MetricsHandler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        # Never log URLs, headers or request bodies.
        pass

    def send_error(self, code, message=None, explain=None):
        # The base handler can echo arbitrary invalid request text in HTML errors.
        self.respond(code)

    def respond(self, status, body=b""):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if body:
            self.wfile.write(body)

    def do_GET(self):
        headers = self.headers.get_all("Authorization", [])
        token = headers[0][7:] if len(headers) == 1 and headers[0].startswith("Bearer ") else ""
        if not TOKEN_PATTERN.fullmatch(token) or not hmac.compare_digest(
            hashlib.sha256(token.encode("ascii")).digest(), self.server.token_hash
        ):
            return self.respond(401)
        if self.path != "/metrics":
            return self.respond(404)
        reading = HOST_METRICS
        if reading is None or time.monotonic() - reading[0] > 20:
            return self.respond(503)
        self.respond(200, reading[1])


class MetricsServer(HTTPServer):
    def get_request(self):
        while True:
            client, peer = self.socket.accept()
            try:
                if ipaddress.ip_address(peer[0]) == self.allowed_peer:
                    client.settimeout(3)
                    return self.tls.wrap_socket(client, server_side=True), peer
            except OSError:
                pass
            client.close()

    def handle_error(self, request, client_address):
        # Do not emit request-related tracebacks.
        pass


def service_unit(name, default):
    unit = os.getenv(name, default)
    if unit and not re.fullmatch(r"[a-zA-Z0-9_.@-]{1,100}\.service", unit):
        raise ValueError("Invalid configured systemd service unit.")
    return unit


def main():
    try:
        bind = ipaddress.ip_address(os.environ["MONITOR_BIND_IP"])
        peer = ipaddress.ip_address(os.environ["MONITOR_ADMIN_IP"])
        if bind.version != peer.version or any(
            address.is_unspecified or address.is_multicast for address in (bind, peer)
        ):
            raise ValueError("The agent needs explicit bind and Admin Web App addresses.")
        port = int(os.getenv("MONITOR_PORT", "9443"))
        if not 1024 <= port <= 65535:
            raise ValueError("The agent port must be between 1024 and 65535.")
        credentials = Path(os.environ["CREDENTIALS_DIRECTORY"])
        digest = (credentials / "token.sha256").read_text(encoding="ascii").strip()
        if not re.fullmatch(r"[0-9a-f]{64}", digest):
            raise ValueError("Invalid agent token hash.")
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.minimum_version = ssl.TLSVersion.TLSv1_2
        tls.load_cert_chain(credentials / "tls.crt", credentials / "tls.key")
        panel_unit = service_unit("MONITOR_PANEL_UNIT", "x-ui.service")
        xray_unit = service_unit("MONITOR_XRAY_UNIT", "")
    except (KeyError, OSError, ValueError):
        raise SystemExit("Invalid or missing agent configuration or TLS credentials.") from None

    MetricsServer.address_family = socket.AF_INET6 if bind.version == 6 else socket.AF_INET
    stop = Event()
    worker = Thread(target=sample, args=(stop, os.getenv("MONITOR_INTERFACE"), panel_unit, xray_unit), daemon=True)
    with MetricsServer((str(bind), port), MetricsHandler) as server:
        server.allowed_peer = peer
        server.token_hash = bytes.fromhex(digest)
        server.tls = tls
        worker.start()
        try:
            with suppress(KeyboardInterrupt):
                server.serve_forever()
        finally:
            stop.set()
            worker.join(timeout=5)


if __name__ == "__main__":
    main()
