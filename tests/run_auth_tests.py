#!/usr/bin/env python3
"""Run the auth/RBAC/MFA end-to-end test against a fresh data folder.

Starts dist/CongDoan-CFC.exe on port 8802 with a clean database, waits for it to
come up, runs tests/auth_flow.py and stops the app again.
"""
import os
import shutil
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EXE = ROOT / "dist" / "CongDoan-CFC.exe"
DATA = Path(os.environ["TEMP"]) / "cdtest-auth"
LEDGERS = r"C:\Users\User\OneDrive - CHINFON\02-CONGDOAN\02-BCTAICHINH"
PORT = 8802


def stop_running():
    subprocess.run(["taskkill", "/F", "/IM", "CongDoan-CFC.exe"],
                   capture_output=True, text=True)


def wait_ready(timeout=30):
    end = time.time() + timeout
    while time.time() < end:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{PORT}/api/health", timeout=2) as r:
                if b'"app"' in r.read():
                    return True
        except Exception:
            time.sleep(0.4)
    return False


def main():
    if not EXE.exists():
        sys.exit(f"missing {EXE} — run build.ps1 first")
    stop_running()
    shutil.rmtree(DATA, ignore_errors=True)
    DATA.mkdir(parents=True, exist_ok=True)
    args = [
        str(EXE), "-port", str(PORT), "-data", str(DATA),
        "-ledgers", LEDGERS, "-no-browser",
    ]
    proc = subprocess.Popen(args)
    try:
        if not wait_ready():
            sys.exit("app did not start")
        time.sleep(0.5)
        rc = subprocess.call([sys.executable, str(ROOT / "tests" / "auth_flow.py")])
        sys.exit(rc)
    finally:
        stop_running()
        proc.wait(timeout=15)


main()
