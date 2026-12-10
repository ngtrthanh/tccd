"""UI/API check for legacy .xls ledgers (2017 history).

Starts the app on port 8807 with a fresh database and the configured ledger
folder, then verifies that the .xls months are imported, rendered and marked as
"khôi phục" (reconstructed) where the file stored totals as formulas.

Usage: python tests/xls_ui_test.py [ledger-folder]
"""
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from http.cookiejar import CookieJar
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EXE = ROOT / "dist" / "CongDoan-CFC.exe"
DATA = Path(os.environ["TEMP"]) / "cdtest-xls"
LEDGERS = sys.argv[1] if len(sys.argv) > 1 else r"C:\Users\User\OneDrive - CHINFON\02-CONGDOAN\02-BCTAICHINH"
PORT = 8807
PASSWORD = "Test!12345"
fails = []


def check(name, cond, extra=""):
    print(("  OK   " if cond else "  FAIL ") + name + ("" if cond else "   -> " + str(extra)[:200]))
    if not cond:
        fails.append(name)


def wait_ready(timeout=40):
    end = time.time() + timeout
    while time.time() < end:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{PORT}/api/health", timeout=2) as r:
                if b'"app"' in r.read():
                    return True
        except Exception:
            pass
        time.sleep(0.5)
    return False


def main():
    subprocess.run(["taskkill", "/F", "/IM", "CongDoan-CFC.exe"], capture_output=True)
    shutil.rmtree(DATA, ignore_errors=True)
    DATA.mkdir(parents=True, exist_ok=True)

    proc = subprocess.Popen([
        str(EXE), "-port", str(PORT), "-data", str(DATA),
        "-ledgers", LEDGERS, "-admin-pass", PASSWORD, "-no-browser",
    ])
    try:
        if not wait_ready():
            sys.exit("app did not start")
        time.sleep(3)  # first-run import finishes asynchronously in the log

        jar = CookieJar()
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        base = f"http://127.0.0.1:{PORT}"

        def req(path, data=None, headers=None):
            body = data.encode() if isinstance(data, str) else data
            hdrs = {"Content-Type": "application/x-www-form-urlencoded"} if data else {}
            hdrs.update(headers or {})
            r = urllib.request.Request(base + path, data=body, headers=hdrs)
            try:
                with opener.open(r, timeout=25) as resp:
                    return resp.status, resp.read().decode("utf-8", "replace")
            except urllib.error.HTTPError as e:
                return e.code, e.read().decode("utf-8", "replace")

        st, _ = req("/login", urllib.parse.urlencode({"username": "admin", "password": PASSWORD}))
        check("login", st == 200, st)

        print("== .xls months rendered ==")
        st, body = req("/monthly/2017-01")
        check("monthly 2017-01 loads", st == 200, st)
        for needle in ("Sổ quỹ", "Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"):
            check(f"section {needle}", needle in body, body[:80])
        check("derived rows marked", "khôi phục" in body, body[:80])
        import re as _re
        check("amounts present", bool(_re.search(r"\d{1,3}(?:\.\d{3})+", body)), body[:120])

        st, body = req("/monthly/2017-06")
        check("monthly 2017-06 loads", st == 200 and "Sổ quỹ" in body, st)

        print("== BCTC ==")
        st, body = req("/summary?year=2017")
        check("BCTC 2017 loads", st == 200, st)
        check("legend mentions reconstruction", "khôi phục" in body, body[:100])
        check("dot marker explained", "·" in body, body[:100])

        print("== import page ==")
        st, body = req("/import")
        check("import page mentions .xls", st == 200 and ".xls" in body, st)

        print("== API ==")
        st, body = req("/api/login", json.dumps({"username": "admin", "password": PASSWORD}),
                       {"Content-Type": "application/json"})
        token = json.loads(body)["token"] if st == 200 else ""
        h = {"Authorization": "Bearer " + token}
        st, body = req("/api/summary?year=2017", headers=h)
        data = json.loads(body)
        check("2017 has 11 periods", st == 200 and len(data["months"]) == 11, (st, len(data.get("months", []))))
        check("2017 revenue > 0", data["totals"]["revenue"] > 1_000_000_000, data["totals"]["revenue"])
        check("2017 closing balance non-zero", data["totals"]["closing"] != 0, data["totals"]["closing"])
        bad = [r for r in data["reconciliation"] if r["diff"] != 0]
        check("2017 reconciliation clean", not bad, bad[:2])

        st, body = req("/api/monthly/2017-01", headers=h)
        per = json.loads(body)
        codes = {l["line_code"] for l in per["book_lines"]}
        check("book statement complete", {"cong_thu", "cong_chi", "ton_cuoi"} <= codes, sorted(codes))
        check("activities imported", per["activity_count"] > 20, per["activity_count"])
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
    print("ALL .XLS CHECKS PASSED")


main()
