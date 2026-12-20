#!/usr/bin/env python3
"""Manage the local HCM release key using Windows DPAPI. No plaintext key is written."""
import argparse
import ctypes
from ctypes import wintypes
import getpass
import hashlib
import os
from pathlib import Path
import secrets
import subprocess
import sys

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

ROOT = Path(__file__).resolve().parents[1]

def protected_directory(path):
    if sys.platform != "win32" or not path.is_dir() or path.is_symlink():
        raise ValueError("A protected Windows directory is required")
    path = path.resolve()
    if path == ROOT or ROOT in path.parents:
        raise ValueError("Signing material must remain outside the repository")
    env = dict(os.environ, HCM_SIGNING_DIR=str(path))
    env.pop("PSModulePath", None)
    check = r"""
$ErrorActionPreference='Stop'
$a=[IO.Directory]::GetAccessControl($env:HCM_SIGNING_DIR)
$me=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
if(-not $a.AreAccessRulesProtected -or $a.Owner -eq ''){exit 1}
foreach($r in $a.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])){
 if($r.AccessControlType -eq 'Allow' -and $r.IdentityReference.Value -notin @($me,'S-1-5-18')){exit 1}
}
"""
    if subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", check],
                      env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
        raise ValueError("Directory ACL must be protected and limited to the current user and SYSTEM")
    return path

def dpapi(data, protect):
    class Blob(ctypes.Structure):
        _fields_ = [("size", wintypes.DWORD), ("data", ctypes.POINTER(ctypes.c_ubyte))]
    buf = ctypes.create_string_buffer(data)
    src = Blob(len(data), ctypes.cast(buf, ctypes.POINTER(ctypes.c_ubyte)))
    out = Blob()
    crypt = ctypes.WinDLL("crypt32", use_last_error=True)
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    if protect:
        fn = crypt.CryptProtectData
        fn.argtypes = [ctypes.POINTER(Blob), wintypes.LPCWSTR, ctypes.c_void_p, ctypes.c_void_p, ctypes.c_void_p, wintypes.DWORD, ctypes.POINTER(Blob)]
        ok = fn(ctypes.byref(src), "HCM release unlock", None, None, None, 1, ctypes.byref(out))
    else:
        fn = crypt.CryptUnprotectData
        fn.argtypes = [ctypes.POINTER(Blob), ctypes.c_void_p, ctypes.c_void_p, ctypes.c_void_p, ctypes.c_void_p, wintypes.DWORD, ctypes.POINTER(Blob)]
        ok = fn(ctypes.byref(src), None, None, None, None, 1, ctypes.byref(out))
    if not ok:
        raise OSError(ctypes.get_last_error(), "DPAPI operation failed")
    kernel.LocalFree.argtypes = [ctypes.c_void_p]
    kernel.LocalFree.restype = ctypes.c_void_p
    try:
        return ctypes.string_at(out.data, out.size)
    finally:
        kernel.LocalFree(ctypes.cast(out.data, ctypes.c_void_p))

def write_new(path, data):
    with path.open("xb") as f:
        f.write(data)
        f.flush()
        os.fsync(f.fileno())

def encrypted(key, password):
    return key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                             serialization.BestAvailableEncryption(password))

def initialize(path):
    if any(path.iterdir()):
        raise ValueError("Signing directory must be empty; existing keys are never replaced")
    persist(path, Ed25519PrivateKey.generate())

def persist(path, key):
    if any(path.iterdir()):
        raise ValueError("Signing directory must be empty; existing keys are never replaced")
    primary = secrets.token_urlsafe(48).encode("ascii")
    backup = secrets.token_urlsafe(48).encode("ascii")
    pub = key.public_key().public_bytes(serialization.Encoding.PEM, serialization.PublicFormat.SubjectPublicKeyInfo)
    for name, content in (("release-private.pem", encrypted(key, primary)),
                          ("release-unlock.dpapi", dpapi(primary, True)),
                          ("recovery-private.pem", encrypted(key, backup)),
                          ("recovery-unlock.dpapi", dpapi(backup, True)),
                          ("release-public.pem", pub),
                          ("release-public.sha256", hashlib.sha256(pub).hexdigest().encode()+b"\n")):
        write_new(path/name, content)
    verify(path)

def verify(path):
    pub = (path/"release-public.pem").read_bytes()
    pin = (path/"release-public.sha256").read_text().strip()
    if hashlib.sha256(pub).hexdigest() != pin:
        raise ValueError("Public fingerprint mismatch")
    for pem, unlock in (("release-private.pem","release-unlock.dpapi"),("recovery-private.pem","recovery-unlock.dpapi")):
        key = serialization.load_pem_private_key((path/pem).read_bytes(), dpapi((path/unlock).read_bytes(), False))
        if not isinstance(key, Ed25519PrivateKey):
            raise ValueError("Ed25519 required")
        derived = key.public_key().public_bytes(serialization.Encoding.PEM, serialization.PublicFormat.SubjectPublicKeyInfo)
        if derived != pub:
            raise ValueError("Key identity mismatch")
        message = b"HCM local signing verification"
        key.public_key().verify(key.sign(message), message)
    print("Verified Ed25519 production key and encrypted recovery copy. Public SHA-256:", pin)

def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=["init","verify","build","export-backup","restore-backup"])
    p.add_argument("--directory", type=Path, required=True)
    p.add_argument("--platform", choices=["linux","windows"])
    p.add_argument("--output", type=Path)
    p.add_argument("--backup", type=Path)
    p.add_argument("--public-key", type=Path)
    argv = sys.argv[1:]
    split = argv.index("--") if "--" in argv else len(argv)
    a = p.parse_args(argv[:split])
    rest = argv[split+1:]
    path = protected_directory(a.directory)
    if a.action == "init":
        if rest: p.error("Unexpected arguments")
        initialize(path)
    elif a.action == "verify":
        if rest: p.error("Unexpected arguments")
        verify(path)
    elif a.action == "restore-backup":
        if rest or not a.backup or not a.public_key: p.error("Provide the portable backup and independently pinned public key")
        if not sys.stdin.isatty(): p.error("Use a local interactive console for recovery")
        password = getpass.getpass("Portable backup passphrase: ")
        key = serialization.load_pem_private_key(a.backup.read_bytes(), password.encode("utf-8"))
        if not isinstance(key, Ed25519PrivateKey): raise ValueError("Ed25519 required")
        pub = key.public_key().public_bytes(serialization.Encoding.PEM,serialization.PublicFormat.SubjectPublicKeyInfo)
        if pub != a.public_key.read_bytes(): raise ValueError("Recovery key does not match pinned public key")
        persist(path, key)
    elif a.action == "export-backup":
        if rest or not a.output: p.error("Specify a new output file in a protected directory")
        if not sys.stdin.isatty(): p.error("Use a local interactive console for backup export")
        target = a.output.absolute()
        protected_directory(target.parent)
        password = getpass.getpass("New portable backup passphrase (at least 16 characters): ")
        if len(password) < 16 or password != getpass.getpass("Confirm passphrase: "):
            raise ValueError("Passphrase too short or confirmation failed")
        key = serialization.load_pem_private_key((path/"recovery-private.pem").read_bytes(),
                                                  dpapi((path/"recovery-unlock.dpapi").read_bytes(),False))
        write_new(target, encrypted(key, password.encode("utf-8")))
        check = serialization.load_pem_private_key(target.read_bytes(), password.encode("utf-8"))
        if check.public_key().public_bytes(serialization.Encoding.PEM,serialization.PublicFormat.SubjectPublicKeyInfo) != (path/"release-public.pem").read_bytes():
            raise ValueError("Export verification failed")
        print("Portable encrypted backup verified.")
    else:
        if not a.platform: p.error("Specify --platform")
        if rest[:1] == ["--"]: rest = rest[1:]
        if any(x.startswith("--signing-key") for x in rest): p.error("Signing key overrides are forbidden")
        verify(path)
        password = dpapi((path/"release-unlock.dpapi").read_bytes(),False)
        builder = ROOT/"scripts"/("build-public-distribution.py" if a.platform=="linux" else "build-windows-distribution.py")
        result = subprocess.run([sys.executable,str(builder),"--signing-key",str(path/"release-private.pem"),
                                 "--signing-key-stdin",*rest],input=password+b"\n")
        raise SystemExit(result.returncode)

if __name__ == "__main__":
    try: main()
    except (ValueError, OSError) as e:
        print("Signing operation failed:", type(e).__name__, file=sys.stderr)
        raise SystemExit(1)
