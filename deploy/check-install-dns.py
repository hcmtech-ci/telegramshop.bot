"""Check the public A/AAAA answers for the installer hostnames."""

import ipaddress
import json
import re
import subprocess
import sys


def command(*args):
    return subprocess.run(args, check=True, capture_output=True, text=True, timeout=12).stdout


def public_address(value, version):
    try:
        address = ipaddress.ip_address(value)
    except ValueError:
        return None
    return address if address.version == version and address.is_global else None


def vps_addresses():
    addresses = {4: set(), 6: set()}
    interfaces = json.loads(command("ip", "-j", "address", "show", "scope", "global"))
    if not isinstance(interfaces, list):
        raise ValueError("Unexpected network interface data from ip.")
    for interface in interfaces:
        entries = interface.get("addr_info") if isinstance(interface, dict) else None
        if not isinstance(entries, list):
            continue
        for item in entries:
            if not isinstance(item, dict):
                continue
            family = item.get("family")
            value = item.get("local")
            if family not in ("inet", "inet6") or not isinstance(value, str):
                continue
            version = 6 if family == "inet6" else 4
            address = public_address(value, version)
            if address:
                addresses[version].add(address)
    # Include the public egress address on VPSs with provider NAT.
    for version, endpoint in ((4, "https://api.ipify.org"), (6, "https://api6.ipify.org")):
        try:
            value = command("curl", f"-{version}", "-fsS", "--noproxy", "*", "--max-time", "5", endpoint)
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            continue
        address = public_address(value.strip(), version)
        if address:
            addresses[version].add(address)
    if not any(addresses.values()):
        raise ValueError("No usable public IPv4 or IPv6 addresses were detected for this VPS.")
    return addresses


def check(hostname, addresses):
    records = []
    for version, kind in ((4, "A"), (6, "AAAA")):
        answer = command("dig", "@1.1.1.1", "+time=3", "+tries=2", "+noall", "+comments", "+answer", hostname, kind)
        if not re.search(r"\bstatus: NOERROR\b", answer):
            raise ValueError(f"Public DNS lookup failed for {hostname} ({kind}). Publish the record and wait for propagation.")
        for line in answer.splitlines():
            fields = line.split()
            if len(fields) != 5 or fields[3] != kind:
                continue
            address = public_address(fields[4], version)
            if address not in addresses[version]:
                raise ValueError(f"{hostname} has a {kind} record for {fields[4]}, which does not match this VPS.")
            records.append(fields[4])
    if not records:
        raise ValueError(f"{hostname} has no public A or AAAA record.")
    print(f"{hostname} resolves to this VPS.")


try:
    detected = vps_addresses()
    for host in sys.argv[1:]:
        check(host, detected)
except (ValueError, OSError, subprocess.SubprocessError) as error:
    print(f"DNS preflight stopped: {error}", file=sys.stderr)
    sys.exit(1)
