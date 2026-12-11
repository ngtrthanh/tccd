"""End-to-end test of the app-only month workflow (no Excel).

Starts the app on port 8809 with a fresh database and the real ledger folder
(so there is history to carry a balance from), then:

  create next month -> enter revenue -> enter entries (quick + bulk)
  -> balances -> mismatch warning -> lock -> writes blocked -> unlock

Usage: python tests/month_workspace_test.py [ledger-folder]
"""
import json
import os
import re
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
DATA = Path(os.environ["TEMP"]) / "cdtest-month"
LEDGERS = sys.argv[1] if len(sys.argv) > 1 else r"C:\Users\User\OneDrive - CHINFON\02-CONGDOAN\02-BCTAICHINH"
PORT = 8809
PASSWORD = "Test!12345"

fails = []


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


class Client:
    def __init__(self):
        self.jar = CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def req(self, path, data=None, headers=None, json_body=None):
        body, hdrs = None, {"Accept": "text/html"}
        if json_body is not None:
            body = json.dumps(json_body).encode()
            hdrs["Content-Type"] = "application/json"
            hdrs["Accept"] = "application/json"
        elif data is not None:
            body = urllib.parse.urlencode(data, doseq=True).encode()
            hdrs["Content-Type"] = "application/x-www-form-urlencoded"
        hdrs.update(headers or {})
        req = urllib.request.Request("http://127.0.0.1:%d%s" % (PORT, path),
                                     data=body, headers=hdrs)
        try:
            with self.opener.open(req, timeout=30) as r:
                return r.status, r.headers, r.read().decode("utf-8", "replace")
        except urllib.error.HTTPError as e:
            return e.code, e.headers, e.read().decode("utf-8", "replace")


def check(name, cond, extra=""):
    print(("  OK   " if cond else "  FAIL ") + name + ("" if cond else "   -> " + str(extra)[:220]))
    if not cond:
        fails.append(name)


def loc(hdr):
    return urllib.parse.unquote_plus(hdr.get("Location", "") or "")


def wait_ready(timeout=45):
    end = time.time() + timeout
    while time.time() < end:
        try:
            with urllib.request.urlopen("http://127.0.0.1:%d/api/health" % PORT, timeout=2) as r:
                if b'"app"' in r.read():
                    return True
        except Exception:
            pass
        time.sleep(0.5)
    return False


def money(v):
    return f"{v:,}".replace(",", ".")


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
        time.sleep(3)

        c = Client()
        st, hdr, _ = c.req("/login", {"username": "admin", "password": PASSWORD})
        check("login", st == 303 and "/login/mfa" not in loc(hdr), (st, loc(hdr)))

        st, _, body = c.req("/api/periods", headers={"Accept": "application/json"})
        periods = json.loads(body)
        check("history imported", st == 200 and len(periods) >= 12, (st, len(periods)))
        latest = periods[0]["period"]          # newest first
        opening = periods[0]["closing_balance"]
        print(f"  latest period in history: {latest} · closing {money(opening)}")

        print("== 1. create the next month (carry forward) ==")
        st, hdr, body = c.req(f"/monthly/{latest}/next", data={})
        check("create-next redirects", st == 303 and "/monthly/" in loc(hdr), (st, loc(hdr), body[:120]))
        new_period = loc(hdr).split("/monthly/")[-1].split("?")[0]
        expected = {"2026-12": "2027-01"}.get(latest)
        if expected:
            check(f"next period is {expected}", new_period == expected, new_period)
        st, _, page = c.req(f"/monthly/{new_period}")
        check("workspace renders", st == 200 and "Thu trong kỳ" in page, st)
        check("marked as app period", "nhập trên app" in page, page[:120])
        check("opening balance carried", money(opening) in page, money(opening))

        print("== 2. revenue ==")
        rev = {"kinh_phi": "300.000.000", "doan_phi": "70.000.000",
               "lai_nh": "5.000.000", "thu_khac": "0"}
        st, hdr, _ = c.req(f"/monthly/{new_period}/revenue", rev)
        check("revenue saved", st == 303 and "Đã lưu" in loc(hdr), (st, loc(hdr)))

        print("== 3. allowance + remittance ==")
        st, hdr, _ = c.req(f"/monthly/{new_period}/other",
                           {"phu_cap": "100.000.000", "nop_tren": "80.000.000"})
        check("other lines saved", st == 303 and "Đã lưu" in loc(hdr), (st, loc(hdr)))

        print("== 4. quick add ==")
        st, hdr, _ = c.req(f"/monthly/{new_period}/add", {
            "book_section": "Thăm hỏi", "description": "Thăm ĐV A ốm nằm viện",
            "department": "Mỏ", "amount": "700.000",
            "doc_date": new_period + "-15", "doc_no": "PC-01",
        })
        check("entry created", st == 303 and "Đã thêm" in loc(hdr), (st, loc(hdr)))

        print("== 5. bulk paste ==")
        bulk_th = "\n".join([
            "Viếng đám tang bố ĐV B | Lò | 1.500.000 | " + new_period + "-16 | PC-02",
            "Mừng đám cưới ĐV C\tĐóng bao\t500.000",
        ])
        st, hdr, _ = c.req(f"/monthly/{new_period}/bulk",
                           {"book_section": "Thăm hỏi", "bulk": bulk_th})
        check("bulk import (thăm hỏi)", st == 303 and "Đã nhập 2 dòng" in loc(hdr), (st, loc(hdr)))

        st, hdr, _ = c.req(f"/monthly/{new_period}/bulk", {
            "book_section": "HĐ phong trào",
            "bulk": "Bồi dưỡng lái xe chở ĐV | | 3.400.000",
        })
        check("bulk import (phong trào)", st == 303 and "Đã nhập 1 dòng" in loc(hdr), (st, loc(hdr)))

        st, hdr, _ = c.req(f"/monthly/{new_period}/bulk", {
            "book_section": "Chi khác",
            "bulk": "Phí ngân hàng | | 27.500\nDòng hỏng | abc",
        })
        check("bulk rejects bad lines atomically", st == 303 and "Không nhập" in loc(hdr), (st, loc(hdr)))

        print("== 6. derived totals ==")
        st, _, body = c.req(f"/api/monthly/{new_period}", headers={"Accept": "application/json"})
        per = json.loads(body)
        lines = {l["line_code"]: l["amount"] for l in per["book_lines"]}
        revenue = 300_000_000 + 70_000_000 + 5_000_000
        expense = 100_000_000 + 700_000 + 1_500_000 + 500_000 + 3_400_000
        remit = 80_000_000
        check("cộng thu", lines.get("cong_thu") == revenue, (lines.get("cong_thu"), revenue))
        check("thăm hỏi = sum of entries", lines.get("tham_hoi") == 2_700_000, lines.get("tham_hoi"))
        check("phong trào = entry", lines.get("phong_trao") == 3_400_000, lines.get("phong_trao"))
        check("cộng chi", lines.get("cong_chi") == expense, (lines.get("cong_chi"), expense))
        check("tổng (I)", lines.get("tong_I") == revenue + opening, lines.get("tong_I"))
        check("tổng (II)", lines.get("tong_II") == expense + remit, lines.get("tong_II"))
        closing = revenue + opening - expense - remit
        check("số dư cuối kỳ", lines.get("ton_cuoi") == closing, (lines.get("ton_cuoi"), closing))

        print("== 7. balances (mismatch then fix) ==")
        st, hdr, _ = c.req(f"/monthly/{new_period}/balances",
                           {"savings": "700.000.000", "current": "0", "cash": "0"})
        check("balances saved", st == 303 and "Đã lưu" in loc(hdr), (st, loc(hdr)))
        st, _, page = c.req(f"/monthly/{new_period}")
        check("mismatch is flagged", "lệch" in page, page[:120])

        st, hdr, _ = c.req(f"/monthly/{new_period}/balances", {
            "savings": "700.000.000",
            "current": "100.000.000",
            "cash": money(closing - 800_000_000).replace(".", "."),
        })
        st, _, page = c.req(f"/monthly/{new_period}")
        check("matching balances show ok", "khớp sổ quỹ" in page, page[:160])

        print("== 8. lock the month ==")
        st, hdr, _ = c.req(f"/monthly/{new_period}/lock", data={})
        check("lock redirects", st == 303 and "Đã khoá" in loc(hdr), (st, loc(hdr)))
        st, _, page = c.req(f"/monthly/{new_period}")
        check("page shows locked", "Đã khoá" in page, page[:120])
        check("no add form when locked", "quickadd" not in page, "")

        st, hdr, _ = c.req(f"/monthly/{new_period}/add", {
            "book_section": "Chi khác", "description": "cố tình sửa khi đã khoá", "amount": "1000"})
        check("entry blocked when locked", st == 303 and "đã khoá" in loc(hdr), (st, loc(hdr)))
        st, hdr, _ = c.req(f"/monthly/{new_period}/revenue", rev)
        check("revenue blocked when locked", st == 303 and "đã khoá" in loc(hdr), (st, loc(hdr)))

        print("== 9. unlock ==")
        st, hdr, _ = c.req(f"/monthly/{new_period}/unlock", {"reason": "sửa sai số"})
        check("unlock redirects", st == 303 and "Đã mở khoá" in loc(hdr), (st, loc(hdr)))
        st, hdr, _ = c.req(f"/monthly/{new_period}/add", {
            "book_section": "Chi khác", "description": "Phí ngân hàng", "amount": "27.500"})
        check("entry allowed after unlock", st == 303 and "Đã thêm" in loc(hdr), (st, loc(hdr)))

        print("== 10. audit trail ==")
        st, _, audit = c.req("/audit")
        for action in ("period.create", "month.revenue", "tx.create", "tx.bulk_create",
                       "month.balances", "period.lock", "period.unlock"):
            check("audit has " + action, action in audit, "")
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
    print("ALL MONTH-WORKSPACE CHECKS PASSED")


main()
