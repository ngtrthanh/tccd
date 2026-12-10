"""End-to-end test of authentication, RBAC and MFA for CongDoan-CFC.

Usage: start the app on port 8802 with a fresh -data folder, then:
    python tests/auth_flow.py
"""
import base64, hashlib, hmac, json, os, re, struct, sys, time, urllib.error, urllib.parse, urllib.request
from http.cookiejar import CookieJar
from pathlib import Path

BASE = "http://127.0.0.1:8802"
DATA = Path(os.environ["TEMP"]) / "cdtest-auth"
fails = []


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    def __init__(self):
        self.jar = CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def req(self, path, data=None, method=None, headers=None, json_body=None):
        body, hdrs = None, {"Accept": "text/html"}
        if json_body is not None:
            body = json.dumps(json_body).encode()
            hdrs["Content-Type"] = "application/json"
            hdrs["Accept"] = "application/json"
        elif data is not None:
            body = urllib.parse.urlencode(data).encode()
            hdrs["Content-Type"] = "application/x-www-form-urlencoded"
        if headers:
            hdrs.update(headers)
        req = urllib.request.Request(BASE + path, data=body, headers=hdrs, method=method)
        try:
            with self.opener.open(req, timeout=20) as r:
                return r.status, r.headers, r.read().decode("utf-8", "replace")
        except urllib.error.HTTPError as e:
            return e.code, e.headers, e.read().decode("utf-8", "replace")


def check(name, cond, extra=""):
    print(("  OK   " if cond else "  FAIL ") + name + ("" if cond else "   -> " + str(extra)[:200]))
    if not cond:
        fails.append(name)


def loc(hdr):
    return urllib.parse.unquote_plus(hdr.get("Location", "") or "")


def totp(secret, at=None):
    key = base64.b32decode(secret.upper() + "=" * ((8 - len(secret) % 8) % 8))
    mac = hmac.new(key, struct.pack(">Q", int((at or time.time()) // 30)), hashlib.sha1).digest()
    off = mac[-1] & 0x0F
    return "%06d" % ((struct.unpack(">I", mac[off:off + 4])[0] & 0x7FFFFFFF) % 1_000_000)


def signin(c, user, pw, code=None):
    st, hdr, body = c.req("/login", {"username": user, "password": pw, "next": "/"})
    if st == 303 and "/login/mfa" in loc(hdr):
        st, hdr, body = c.req("/login/mfa", {"code": code or ""})
    return st, hdr, body


def main():
    print("== 1. bootstrap & anonymous access ==")
    pwfile = DATA / "admin-password.txt"
    check("admin-password.txt created", pwfile.exists())
    admin_pw = ""
    if pwfile.exists():
        m = re.search(r"Mật khẩu\s*:\s*(\S+)", pwfile.read_text(encoding="utf-8"))
        admin_pw = m.group(1) if m else ""
    check("generated admin password parsed", len(admin_pw) > 8, admin_pw)

    anon = Client()
    st, hdr, _ = anon.req("/")
    check("anonymous GET / redirects to /login", st == 303 and "/login" in loc(hdr), (st, loc(hdr)))
    st, _, body = anon.req("/login")
    check("login page shows bootstrap hint", st == 200 and "admin-password.txt" in body, st)
    st, _, body = anon.req("/api/summary?year=2026")
    check("anonymous API returns 401 JSON", st == 401 and "cần đăng nhập" in body, st)
    st, _, body = anon.req("/api/health")
    check("health probe public & minimal", st == 200 and "auth_required" in body and '"db"' not in body, st)

    print("== 2. wrong password ==")
    c = Client()
    st, _, body = c.req("/login", {"username": "admin", "password": "wrong-password"})
    check("wrong password rejected", st == 200 and "không đúng" in body, st)

    print("== 3. forced password change on first login ==")
    st, hdr, _ = c.req("/login", {"username": "admin", "password": admin_pw, "next": "/"})
    check("login with generated password", st == 303, st)
    st, hdr, _ = c.req("/")
    check("dashboard blocked until password changed", st == 303 and "profile" in loc(hdr), (st, loc(hdr)))
    st, _, body = c.req("/profile")
    check("profile page renders", st == 200 and "Đổi mật khẩu" in body, st)
    PASSWORD = "Tr4iDat!2026"
    st, hdr, body = c.req("/profile/password",
                          {"current": admin_pw, "new_password": PASSWORD, "confirm": PASSWORD})
    check("password changed", st == 303 and "ok=1" in loc(hdr), (st, loc(hdr), body[:120]))
    st, _, body = c.req("/")
    check("dashboard accessible", st == 200 and "Tổng quan quỹ công đoàn" in body, st)

    print("== 4. admin user management ==")
    st, _, body = c.req("/users")
    check("admin sees users page", st == 200 and "Ma trận phân quyền" in body, st)
    st, hdr, body = c.req("/users", {"username": "ketoan", "display_name": "Kế toán viên",
                                     "role": "accountant", "password": "Ket0an!2026"})
    check("created accountant", st == 303 and "Đã tạo" in loc(hdr), (st, loc(hdr), body[:120]))
    st, hdr, body = c.req("/users", {"username": "xem", "display_name": "Người xem",
                                     "role": "viewer", "password": "Xem0nly!2026"})
    check("created viewer", st == 303 and "Đã tạo" in loc(hdr), (st, loc(hdr), body[:120]))
    st, _, body = c.req("/audit")
    check("audit log lists user.create", st == 200 and "user.create" in body, st)

    print("== 5. API token auth ==")
    api = Client()
    st, _, body = api.req("/api/login", json_body={"username": "admin", "password": PASSWORD})
    token = json.loads(body).get("token", "") if st == 200 else ""
    check("API login returns HS256 JWT", st == 200 and token.count(".") == 2, (st, body[:120]))
    st, _, body = api.req("/api/summary?year=2026", headers={"Authorization": "Bearer " + token})
    check("Bearer token accepted", st == 200 and '"totals"' in body, st)
    st, _, _ = api.req("/api/summary?year=2026", headers={"Authorization": "Bearer " + token[:-3] + "abc"})
    check("tampered JWT rejected", st == 401, st)
    st, _, body = api.req("/api/me", headers={"Authorization": "Bearer " + token})
    check("/api/me reports admin role", st == 200 and json.loads(body).get("role") == "admin", body[:120])

    print("== 6. accountant role ==")
    acc = Client()
    st, _, _ = signin(acc, "ketoan", "Ket0an!2026")
    check("accountant can sign in", st == 303, st)
    st, _, body = acc.req("/activities?year=2026")
    check("accountant sees add button", st == 200 and "Thêm dòng" in body, st)
    st, hdr, body = acc.req("/activities", {"period": "2026-11", "book_section": "HĐ phong trào",
                                            "category": "", "description": "RBAC test chi",
                                            "department": "Mỏ", "amount": "500.000", "note": "test"})
    check("accountant may create a transaction", st == 303 and "Đã thêm" in loc(hdr),
          (st, loc(hdr), body[:160]))
    st, _, body = acc.req("/users")
    check("accountant blocked from /users", st == 403 and "Không có quyền" in body, st)
    st, _, _ = acc.req("/api/quit", method="POST")
    check("accountant blocked from quit", st == 403, st)
    st, _, _ = acc.req("/audit")
    check("accountant blocked from audit", st == 403, st)
    st, hdr, _ = acc.req("/summary/edit", {"year": "2026", "period": "2026-11",
                                           "line_code": "nop_tren", "amount": "123456"})
    check("accountant may edit book line", st == 303 and "Đã cập nhật" in loc(hdr), (st, loc(hdr)))

    print("== 7. viewer role ==")
    vw = Client()
    st, _, _ = signin(vw, "xem", "Xem0nly!2026")
    check("viewer can sign in", st == 303, st)
    st, _, body = vw.req("/summary?year=2026")
    check("viewer reads BCTC", st == 200 and "Báo cáo tài chính công đoàn" in body, st)
    st, _, body = vw.req("/activities?year=2026")
    check("viewer sees no add button", st == 200 and "Thêm dòng" not in body, st)
    st, _, _ = vw.req("/activities", {"period": "2026-11", "book_section": "Chi khác",
                                      "description": "viewer must not write", "amount": "1000"})
    check("viewer create blocked", st == 403, st)
    st, _, _ = vw.req("/summary/edit", {"year": "2026", "period": "2026-11",
                                        "line_code": "nop_tren", "amount": "1"})
    check("viewer book edit blocked", st == 403, st)
    st, _, body = vw.req("/import")
    check("viewer import page is read-only", st == 200 and "chỉ được xem" in body, st)
    st, _, _ = vw.req("/import/scan", method="POST", data={})
    check("viewer scan blocked", st == 403, st)
    st, _, _ = vw.req("/users")
    check("viewer blocked from /users", st == 403, st)

    print("== 8. MFA enrolment ==")
    st, hdr, _ = c.req("/profile/mfa/start", data={})
    check("MFA setup started", st == 303, st)
    st, _, body = c.req("/profile/mfa")
    m = re.search(r'<p class="secret"><code>([A-Z2-7]+)</code>', body)
    secret = m.group(1) if m else ""
    check("QR code + secret rendered", st == 200 and secret and "data:image/png;base64," in body,
          (st, secret, "QR" in body))
    st, _, body = c.req("/profile/mfa/confirm", {"code": totp(secret)})
    codes = re.findall(r"<code>([0-9A-F]{5}-[0-9A-F]{5})</code>", body)
    check("MFA enabled and 10 recovery codes shown", st == 200 and len(codes) == 10, (st, len(codes)))

    print("== 9. MFA login ==")
    c.req("/logout", data={})
    mfa = Client()
    st, hdr, _ = mfa.req("/login", {"username": "admin", "password": PASSWORD})
    check("password step asks for MFA", st == 303 and "/login/mfa" in loc(hdr), (st, loc(hdr)))
    st, _, body = mfa.req("/login/mfa", {"code": "000000"})
    check("wrong TOTP rejected", st == 200 and "không đúng" in body, st)
    st, hdr, _ = mfa.req("/login/mfa", {"code": totp(secret)})
    check("correct TOTP accepted", st == 303, (st, loc(hdr)))
    st, _, body = mfa.req("/")
    check("MFA session works", st == 200, st)

    print("== 10. recovery codes are single use ==")
    mfa.req("/logout", data={})
    rc = Client()
    rc.req("/login", {"username": "admin", "password": PASSWORD})
    st, hdr, _ = rc.req("/login/mfa", {"code": codes[0]})
    check("recovery code accepted", st == 303, (st, loc(hdr)))
    rc.req("/logout", data={})
    rc2 = Client()
    rc2.req("/login", {"username": "admin", "password": PASSWORD})
    st, _, body = rc2.req("/login/mfa", {"code": codes[0]})
    check("recovery code cannot be reused", st == 200 and "không đúng" in body, st)
    st, hdr, _ = rc2.req("/login/mfa", {"code": codes[1]})
    check("next recovery code works", st == 303, (st, loc(hdr)))

    print("== 11. session revocation after an admin password reset ==")
    admin = Client()
    st, hdr, _ = admin.req("/login", {"username": "admin", "password": PASSWORD})
    st, hdr, _ = admin.req("/login/mfa", {"code": totp(secret)})
    st, _, users_html = admin.req("/users")
    m = re.search(r'/users/(\d+)"[^>]*>xem<', users_html)
    vid = m.group(1) if m else ""
    check("found viewer id in users page", vid != "", users_html[:160])
    victim = Client()
    st, _, _ = signin(victim, "xem", "Xem0nly!2026")
    check("old viewer session active", victim.req("/")[0] == 200)
    st, hdr, _ = admin.req("/users/" + vid, {"display_name": "Người xem", "role": "viewer",
                                             "new_password": "Xem!Reset2027"})
    check("admin reset the viewer password", st == 303 and "Đã cập nhật" in loc(hdr), (st, loc(hdr)))
    st, _, _ = victim.req("/")
    check("old session revoked after reset", st == 303, st)
    st, _, _ = signin(victim, "xem", "Xem!Reset2027")
    check("viewer signs in with the new password", st == 303 and victim.req("/")[0] == 200, st)

    print("== 12. CSRF origin guard ==")
    st, _, _ = admin.req("/activities", {"period": "2026-11", "book_section": "Chi khác",
                                         "description": "csrf", "amount": "1000"},
                         headers={"Origin": "http://evil.example"})
    check("cross-origin POST rejected", st == 403, st)
    st, hdr, _ = admin.req("/activities", {"period": "2026-11", "book_section": "Chi khác",
                                           "description": "same-origin ok", "amount": "1000"},
                           headers={"Origin": BASE})
    check("same-origin POST accepted", st == 303, (st, loc(hdr)))

    # host/origin variations that must NOT be treated as cross-site
    variants = [
        ("localhost origin", {"Origin": BASE.replace("127.0.0.1", "localhost")}),
        ("origin without port", {"Origin": "http://127.0.0.1"}),
        ("proxy stripped port from Host", {"Host": "127.0.0.1", "Origin": BASE}),
        ("opaque origin null", {"Origin": "null"}),
        ("Sec-Fetch-Site same-origin", {"Sec-Fetch-Site": "same-origin",
                                        "Origin": "http://localhost:9999"}),
    ]
    for name, headers in variants:
        st, hdr, body = admin.req("/activities", {"period": "2026-11", "book_section": "Chi khác",
                                                  "description": "variant " + name, "amount": "1000"},
                                  headers=headers)
        check("accepted: " + name, st == 303, (st, body[:120]))
    st, _, body = admin.req("/activities", {"period": "2026-11", "book_section": "Chi khác",
                                            "description": "lan host", "amount": "1000"},
                            headers={"Origin": "http://192.168.1.50:8080"})
    check("rejected: LAN origin", st == 403, st)

    print("== 13. last-admin protection ==")
    st, _, users_html = admin.req("/users")
    m = re.search(r'/users/(\d+)"[^>]*>admin<', users_html)
    aid = m.group(1) if m else ""
    st, hdr, _ = admin.req("/users/" + aid, {"display_name": "Quản trị viên", "role": "viewer"})
    check("cannot demote yourself", st == 303 and "Không thể tự hạ quyền" in loc(hdr), (st, loc(hdr)))
    st, hdr, _ = admin.req("/users/" + aid + "/delete", data={})
    check("cannot delete yourself", st == 303 and "Không thể xoá" in loc(hdr), (st, loc(hdr)))

    print("== 14. IP allowlist settings ==")
    st, _, body = admin.req("/settings")
    check("admin sees settings page", st == 200 and "Danh sách IP được phép" in body, st)
    check("settings shows client IP", "127.0.0.1" in body, body[:120])
    st, _, _ = acc.req("/settings")
    check("accountant blocked from settings", st == 403, st)
    vw2 = Client()
    signin(vw2, "xem", "Xem!Reset2027")
    st, _, _ = vw2.req("/settings")
    check("viewer blocked from settings", st == 403, st)
    st, _, body = admin.req("/settings", {"allowlist": "not-an-ip", "enabled": "1"})
    check("invalid entry rejected", st == 200 and "không hợp lệ" in body, (st, body[:120]))
    st, hdr, _ = admin.req("/settings", {"allowlist": "127.0.0.1\n192.168.16.0/24"})
    check("allowlist saved (disabled)", st == 303 and "Đã lưu" in loc(hdr), (st, loc(hdr)))
    st, _, body = admin.req("/settings")
    check("rule visible after save", st == 200 and "192.168.16.0/24" in body, st)
    st, _, _ = admin.req("/")
    check("loopback still allowed", st == 200, st)

    print()
    if fails:
        print("FAILED (%d): %s" % (len(fails), fails))
        sys.exit(1)
    print("ALL CHECKS PASSED")


main()
