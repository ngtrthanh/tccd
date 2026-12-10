"""End-to-end test of the IP allowlist (whitelist).

Binds the app to 0.0.0.0 on port 8804 with a fresh database, then connects from
the machine's LAN address so the allowlist can actually block a real client.

Usage: python tests/ip_allowlist_test.py
"""
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EXE = ROOT / "dist" / "CongDoan-CFC.exe"
CLI = ROOT / "dist" / "congdoan-cli.exe"
DATA = Path(os.environ["TEMP"]) / "cdtest-ipacl"
PORT = 8804
fails = []


def check(name, cond, extra=""):
    print(("  OK   " if cond else "  FAIL ") + name + ("" if cond else "   -> " + str(extra)[:200]))
    if not cond:
        fails.append(name)


def lan_ip():
    """Best local address other hosts would use to reach this machine."""
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        s.connect(("192.168.16.1", 9))  # no packets are sent for UDP connect
        return s.getsockname()[0]
    except Exception:
        return None
    finally:
        s.close()


def get(url, headers=None, timeout=6):
    req = urllib.request.Request(url, headers=headers or {})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")


def cli(*args):
    out = subprocess.run([str(CLI), *args], cwd=str(ROOT), capture_output=True, text=True, encoding="utf-8", errors="replace")
    return out.returncode, (out.stdout or "") + (out.stderr or "")


def wait_ready(base, timeout=25):
    end = time.time() + timeout
    while time.time() < end:
        try:
            st, body = get(base + "/api/health", timeout=2)
            if st == 200 and '"app"' in body:
                return True
        except Exception:
            pass
        time.sleep(0.4)
    return False


def main():
    ip = lan_ip()
    if not ip or ip.startswith("127."):
        sys.exit("không xác định được IP LAN — bỏ qua kiểm thử")
    print(f"LAN IP: {ip} · cổng {PORT}")
    base = f"http://{ip}:{PORT}"

    subprocess.run(["taskkill", "/F", "/IM", "CongDoan-CFC.exe"], capture_output=True)
    shutil.rmtree(DATA, ignore_errors=True)
    DATA.mkdir(parents=True, exist_ok=True)
    proc = subprocess.Popen([str(EXE), "-port", str(PORT), "-bind", "0.0.0.0",
                             "-data", str(DATA), "-no-browser", "-no-auth"])
    try:
        if not wait_ready("http://127.0.0.1:" + str(PORT)):
            sys.exit("app did not start")
        time.sleep(2.5)  # let the ACL cache load

        print("== 1. allowlist disabled => LAN client allowed ==")
        st, body = get(base + "/login")
        check("LAN client reaches the app", st == 200, st)

        print("== 2. enable allowlist WITHOUT the LAN address ==")
        rc, out = cli("allowlist", "-set", "10.9.9.9/32", "-enable", "-db", str(DATA / "congdoan.db"))
        check("CLI saved the allowlist", rc == 0 and "BẬT" in out, out.strip()[:120])
        time.sleep(3)  # the running app reloads the rules within ~2s
        st, body = get(base + "/login")
        check("LAN client now blocked (403)", st == 403 and "IP không được phép" in body, (st, body[:80]))
        st, body = get(base + "/api/health")
        check("blocked even on JSON API", st == 403 and "ip_not_allowed" in body, (st, body[:120]))
        st, _ = get(base + "/api/health", headers={"X-Forwarded-For": "10.9.9.9"})
        check("X-Forwarded-For cannot spoof the allowlist", st == 403, st)
        st, _ = get("http://127.0.0.1:%d/login" % PORT)
        check("loopback always allowed (no lockout)", st == 200, st)

        print("== 3. add the LAN subnet => allowed again ==")
        rc, out = cli("allowlist", "-add", ip.rsplit(".", 1)[0] + ".0/24", "-db", str(DATA / "congdoan.db"))
        check("CLI added the subnet", rc == 0, out.strip()[:120])
        time.sleep(3)
        st, _ = get(base + "/login")
        check("LAN client allowed after adding subnet", st == 200, st)

        print("== 4. remove the subnet => blocked, single IP => allowed ==")
        cli("allowlist", "-remove", ip.rsplit(".", 1)[0] + ".0/24", "-db", str(DATA / "congdoan.db"))
        time.sleep(3)
        st, _ = get(base + "/login")
        check("removing the subnet blocks again", st == 403, st)
        cli("allowlist", "-add", ip, "-db", str(DATA / "congdoan.db"))
        time.sleep(3)
        st, _ = get(base + "/login")
        check("single IP entry works", st == 200, st)

        print("== 5. disable => everything allowed ==")
        cli("allowlist", "-disable", "-db", str(DATA / "congdoan.db"))
        time.sleep(3)
        st, _ = get(base + "/login")
        check("disabled allowlist allows all", st == 200, st)

        print("== 6. UI keeps the rules ==")
        rc, out = cli("allowlist", "-show", "-db", str(DATA / "congdoan.db"))
        check("rules persisted in the database", ip in out, out.strip()[:160])
        check("state persisted as disabled", "TẮT" in out, out.strip()[:160])
    finally:
        subprocess.run(["taskkill", "/F", "/IM", "CongDoan-CFC.exe"], capture_output=True)
        try:
            proc.wait(timeout=10)
        except Exception:
            pass

    print()
    if fails:
        print("FAILED (%d): %s" % (len(fails), fails))
        sys.exit(1)
    print("ALL IP-ALLOWLIST CHECKS PASSED")


main()
