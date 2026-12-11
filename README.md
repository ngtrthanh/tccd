# CongDoan-CFC — Quản lý thu chi & Báo cáo tài chính công đoàn

Ứng dụng desktop cục bộ (Go + SQLite) đọc các **sổ tháng Excel** trong một thư mục được cấu hình,
lưu vào cơ sở dữ liệu và mở giao diện web ngay trên máy — có **đăng nhập, phân quyền (RBAC) và MFA**.

* **Sổ hoạt động thu chi** — tra cứu, lọc, thêm/sửa/xoá từng dòng phát sinh;
* **Báo cáo tài chính công đoàn (BCTC)** — mẫu *“Báo cáo quỹ công đoàn”* theo tháng + lũy kế năm, in/xuất CSV;
* **Sổ tháng** — sổ quỹ + 4 sổ chi tiết (Thăm hỏi, HĐ phong trào, Hành chính, Chi khác) kèm đối chiếu;
  **từ 01/2027 nhập trực tiếp trên app** (bỏ Excel): thu, chi, số dư, tự tính sổ quỹ, khoá sổ tháng —
  xem [docs/PLAN-2027-NO-EXCEL.md](docs/PLAN-2027-NO-EXCEL.md);
* **Tổng quan** — KPI, biểu đồ thu–chi, cơ cấu chi, chăm lo đoàn viên, đơn vị;
* **Tiết kiệm & lãi**; **Nhập sổ** (quét thư mục, nhập bù lịch sử);
* **Người dùng & phân quyền** — admin / accountant / viewer, MFA (TOTP), nhật ký bảo mật;
* **JSON API** có xác thực JWT (Bearer) cho tích hợp.
* **Bản server**: Docker image static (distroless, non-root) hoặc systemd — xem mục 13.

---

## 1. Chạy như một ứng dụng desktop (không cần cửa sổ cmd)

```
app\dist\CongDoan-CFC.exe     ← nhấp đôi
```

* Bản build **windowsgui** (`-H=windowsgui`): **không hiện cửa sổ cmd/console**.
* Tự mở trình duyệt tại `http://127.0.0.1:8080/` → **trang đăng nhập**.
* **Lần chạy đầu** tạo CSDL `data\congdoan.db`, tạo tài khoản **admin** với mật khẩu sinh tự động
  ghi tại `data\admin-password.txt`, và tự nhập các tệp sổ tháng tìm thấy (khi CSDL còn trống).
* Nhấp đôi lần thứ hai: nhận ra phiên đang chạy, chỉ mở lại trình duyệt.
* Cổng 8080 bận → tự chuyển 8081, 8082… (nhớ trong `data\.last-port`).
* **Tắt ứng dụng:** link *“Tắt ứng dụng”* ở chân trang (chỉ admin) hoặc Task Manager.

Tuỳ chọn dòng lệnh (dùng khi tạo shortcut):

```powershell
CongDoan-CFC.exe -port 8080 -no-browser
CongDoan-CFC.exe -data "D:\CongDoan" -ledgers "C:\...\02-BCTAICHINH"
CongDoan-CFC.exe -admin-pass "MatKhauManh!2026"      # mật khẩu admin cho lần chạy đầu
CongDoan-CFC.exe -require-mfa                        # bắt buộc mọi tài khoản bật MFA
CongDoan-CFC.exe -bind 0.0.0.0                       # mở trong LAN (mặc định chỉ 127.0.0.1)
CongDoan-CFC.exe -no-auth                            # TẮT xác thực (chỉ máy tin cậy)
```

| Cờ | Ý nghĩa |
|---|---|
| `-data <dir>` | thư mục dữ liệu (mặc định `<thư mục exe>\data`): `congdoan.db`, `congdoan.log`, `admin-password.txt` |
| `-db <file>` | tệp SQLite cụ thể (mặc định `<data>\congdoan.db`) |
| `-ledgers <dir>` | thư mục sổ tháng .xlsx (ghi đè thư mục đã lưu trong CSDL) |
| `-port <n>` / `-no-browser` | cổng HTTP (mặc định 8080) / không tự mở trình duyệt |
| `-bind <addr>` | địa chỉ lắng nghe: `127.0.0.1` (mặc định, chỉ máy này) hoặc `0.0.0.0` để mở trong LAN |
| `-admin-pass` / `-require-mfa` / `-no-auth` | mật khẩu admin lần đầu / bắt buộc MFA / tắt xác thực |

Biến môi trường (tiện cho Docker/systemd):

| Biến | Ý nghĩa |
|---|---|
| `CONGDOAN_DATA` | thư mục dữ liệu mặc định (container: `/data`) |
| `CONGDOAN_LEDGERS` | thư mục sổ tháng mặc định (container: `/ledgers`) |

## 2. Đăng nhập, phân quyền, MFA

| Vai trò | Xem báo cáo | Sửa thu chi & sổ quỹ | Nhập sổ tháng | Người dùng / nhật ký | Tắt app |
|---|:--:|:--:|:--:|:--:|:--:|
| **admin** (Quản trị) | ✓ | ✓ | ✓ | ✓ | ✓ |
| **accountant** (Kế toán) | ✓ | ✓ | ✓ | — | — |
| **viewer** (Chỉ xem) | ✓ | — | — | — | — |

* **Mật khẩu**: PBKDF2-HMAC-SHA256 (210.000 vòng, salt ngẫu nhiên) — không lưu mật khẩu gốc.
* **Phiên**: JWT HS256 trong cookie `HttpOnly` + `SameSite=Strict`, hạn 8 giờ; khoá ký sinh ngẫu nhiên
  và lưu trong CSDL. Đổi mật khẩu / đặt lại MFA / “kết thúc mọi phiên” sẽ **thu hồi toàn bộ token cũ**
  (`token_version`).
* **MFA (tuỳ chọn từng tài khoản)**: TOTP 6 số / 30 giây (Google Authenticator, Microsoft Authenticator,
  1Password, Authy), kèm **10 mã dự phòng** dùng một lần; khoá bí mật hiển thị bằng **mã QR** sinh tại máy
  (không gọi dịch vụ ngoài). Bật/tắt tại **Tài khoản của tôi → Xác thực 2 lớp**. `-require-mfa` bắt buộc.
* **Chống dò mật khẩu**: khoá tạm 5 phút sau 5 lần sai (theo tài khoản + IP).
* **CSRF**: cookie `SameSite=Strict` + kiểm tra `Origin`/`Sec-Fetch-Site` với mọi POST/PUT/DELETE.
* **Danh sách IP được phép (whitelist)** — xem mục 3 bên dưới.
* **Nhật ký bảo mật** (`/audit`, chỉ admin): đăng nhập thành công/thất bại/bị chặn, MFA, đổi mật khẩu,
  tạo/sửa/xoá người dùng, đặt lại mật khẩu/MFA, nhập sổ, tắt ứng dụng.
* **Bảo vệ cuối cùng**: không thể tự hạ quyền/tự khoá/tự xoá; luôn phải còn ít nhất 1 admin hoạt động.
* **API**: `POST /api/login` → JWT; gọi tiếp bằng `Authorization: Bearer <token>`.
* Chỉ lắng nghe `127.0.0.1`; thêm header `X-Content-Type-Options`, `X-Frame-Options: DENY`,
  `Referrer-Policy`, CSP.

## 3. Danh sách IP được phép (whitelist)

Quản trị vào **Cài đặt** (`/settings`) để bật/tắt và nhập danh sách:

```
127.0.0.1
192.168.16.0/24        # dải LAN của công ty
192.168.16.214         # máy kế toán
# dòng bắt đầu bằng # là ghi chú
```

* Mỗi dòng là **IP** (`192.168.1.20`) hoặc **dải CIDR** (`192.168.1.0/24`); hỗ trợ IPv4, IPv6.
* **Máy cục bộ** (`127.0.0.1`, `::1`) **luôn được phép** — tránh tự khoá mình ra ngoài.
* Danh sách rỗng hoặc đang tắt ⇒ mọi IP đều vào được (mặc định).
* IP ngoài danh sách nhận **403 “IP không được phép”** (JSON `{"action":"ip_not_allowed"}` cho API) và bị ghi log.
* `X-Forwarded-For` **bị bỏ qua** — không thể giả IP để vượt whitelist. Nếu đặt sau reverse proxy,
  mọi request sẽ có IP `127.0.0.1` và whitelist không phân biệt được.
* Thay đổi có hiệu lực sau ~2 giây, kể cả khi sửa bằng **CLI** (đường cứu hộ khi tự khoá).
* Muốn máy khác trong LAN truy cập: chạy với `-bind 0.0.0.0` rồi thêm dải mạng của họ.

Cứu hộ khi tự khoá (chạy trên máy chủ):

```powershell
congdoan-cli.exe allowlist -show
congdoan-cli.exe allowlist -add 192.168.16.0/24
congdoan-cli.exe allowlist -remove 10.0.0.0/8
congdoan-cli.exe allowlist -disable
```

## 4. Thư mục sổ tháng (scan folder)

Đang cấu hình: **`C:\Users\User\OneDrive - CHINFON\02-CONGDOAN\02-BCTAICHINH`**

* Đặt/đổi ngay trong ứng dụng: **Nhập sổ → Thư mục sổ tháng → Lưu thư mục** (lưu vào CSDL, dùng cho các lần sau).
* Hoặc dòng lệnh: `congdoan-cli.exe ledger -set "<đường dẫn>"` (xem lại: `congdoan-cli.exe ledger`).
* Kỳ được nhận diện từ **tên tệp** (`2026-Nov.xlsx`, `11-2026.xlsx`) hoặc từ ô **“Tháng …”** trong sheet
  `Tổng hợp` nếu tên tệp không chứa kỳ.
* Tệp **`.xls`** (Excel 97-2003) và **báo cáo không phải sổ tháng** (ví dụ `QUYẾT TOÁN 06-2022.xlsx`) được
  **bỏ qua kèm lý do** trong kết quả quét — không gây lỗi.
* Mỗi lần nhập một kỳ sẽ **thay thế toàn bộ** dữ liệu của kỳ đó (idempotent); dòng *nhập tay* của kỳ đó
  bị thay thế và số dòng bị xoá được báo lại.

## 5. Build

```powershell
cd app
.\build.cmd          # hoặc: powershell -ExecutionPolicy Bypass -File .\build.ps1
```

| Tệp | Subsystem | Dùng cho |
|---|---|---|
| `dist\CongDoan-CFC.exe` | GUI (không console) | người dùng — nhấp đôi là chạy |
| `dist\congdoan-cli.exe` | Console | quản trị: `import`, `ledger`, `report`, `doctor` |
| `dist\HUONG-DAN.txt` | — | hướng dẫn tiếng Việt cho người dùng cuối |

Build dùng `CGO_ENABLED=0 -trimpath -ldflags "-s -w"` (bản GUI thêm `-H=windowsgui`), script tự kiểm tra
subsystem của tệp .exe. CI tương đương: `.github/workflows/go-win-build.yml`.

Kiểm thử tự động (bật app ở cổng 8802 với CSDL tạm, chạy 50+ kiểm tra auth/RBAC/MFA):

```powershell
python tests\run_auth_tests.py
python tests\ip_allowlist_test.py     # whitelist IP (bind 0.0.0.0, client LAN thật)
python tests\xls_ui_test.py           # sổ .xls: nhập, hiển thị, dấu "khôi phục", đối chiếu
python tests\month_workspace_test.py  # kỳ nhập trên app: tạo kỳ, thu, chi, số dư, khoá/mở
```

## 6. Dòng lệnh

```powershell
dist\congdoan-cli.exe import                  # nhập mọi sổ tháng (.xlsx + .xls) trong thư mục đã lưu
dist\congdoan-cli.exe import -only-missing    # chỉ nhập kỳ còn thiếu
dist\congdoan-cli.exe import -ledgers "D:\SoThang" -save   # đổi thư mục + ghi nhớ
dist\congdoan-cli.exe import -since 2026-01
dist\congdoan-cli.exe ledger -set "C:\...\02-BCTAICHINH"   # xem/đặt thư mục sổ tháng
dist\congdoan-cli.exe allowlist -show                        # xem/bật/tắt danh sách IP
congdoan-cli.exe allowlist -set "127.0.0.1,192.168.16.0/24" -enable
dist\congdoan-cli.exe report -year 2026 -out BC2026.json   # -no-ledger để bỏ sổ chi tiết
dist\congdoan-cli.exe doctor                  # danh sách kỳ + đối chiếu chi tiết ↔ sổ quỹ
dist\congdoan-cli.exe passwd -list            # liệt kê tài khoản
congdoan-cli.exe passwd -user admin -disable-mfa          # đặt lại mật khẩu admin (sinh tự động)
congdoan-cli.exe passwd -user ketoan -password "MatKhau!2026" -role accountant
congdoan-cli.exe healthcheck -port 8080       # 0 = khỏe, 1 = lỗi (dùng cho Docker)
```

`passwd` là **đường cứu hộ**: chạy được trên máy chứa CSDL, không cần mật khẩu cũ; nó cũng
thu hồi mọi phiên đăng nhập cũ và có thể tắt MFA (`-disable-mfa`), mở khoá (`-enable`), đổi vai trò (`-role`).

## 7. Màn hình

| Đường dẫn | Nội dung | Quyền |
|---|---|---|
| `/login`, `/login/mfa` | Đăng nhập, xác thực 2 lớp | công khai |
| `/` | Tổng quan: KPI, biểu đồ, cơ cấu chi, chăm lo, top hoạt động | mọi vai trò |
| `/summary` | **BCTC** I/II/III × tháng + lũy kế, đối chiếu, in A4, CSV | xem: mọi · sửa: admin/kế toán |
| `/monthly/{kỳ}` | **Sổ tháng = bàn làm việc của kế toán**: nhập thu, phụ cấp, nộp cấp trên; thêm nhanh / dán nhiều dòng cho 4 sổ chi; nhập cơ cấu số dư + kiểm tra khớp; tạo kỳ sau (kế thừa số dư); khoá/mở khoá sổ | xem: mọi · nhập: admin/kế toán · khoá: admin |
| `/activities` | Sổ hoạt động: lọc/sắp xếp/phân trang/CSV | xem: mọi · thêm/sửa: admin/kế toán |
| `/savings` | Tiết kiệm & lãi | mọi vai trò |
| `/import` | Thư mục sổ tháng, quét & nhập, lịch sử | xem: mọi · nhập: admin/kế toán |
| `/profile`, `/profile/mfa` | Đổi mật khẩu, bật/tắt MFA, mã dự phòng | chính chủ |
| `/users`, `/users/{id}` | Người dùng & phân quyền | admin |
| `/settings` | **Cài đặt bảo mật & mạng** (whitelist IP, thông tin kết nối) | admin |
| `/audit` | Nhật ký bảo mật | admin |
| `/quit` | Tắt ứng dụng | admin |

## 8. JSON API

```powershell
# lấy token
$body = @{ username = "admin"; password = "..." } | ConvertTo-Json
$tok = (Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/api/login `
        -ContentType application/json -Body $body).token
# gọi API
Invoke-RestMethod -Uri "http://127.0.0.1:8080/api/report?year=2026" -Headers @{ Authorization = "Bearer $tok" }
```

| Endpoint | Nội dung |
|---|---|
| `POST /api/login` | `{username,password,totp?}` → `{token, expires_at, user}` (TOTP bắt buộc nếu tài khoản bật MFA) |
| `GET /api/me` | thông tin phiên: vai trò, quyền, hạn token |
| `GET /api/health` | probe công khai tối thiểu (dùng để nhận biết phiên đang chạy) |
| `GET /api/summary?year=2026` | totals, months, sections, categories, departments, balances, reconciliation |
| `GET /api/monthly/2026-11` | book_lines, activities, balances, categories của một kỳ |
| `GET /api/activities?...` | dòng thu chi + count/sum (lọc như UI) |
| `GET /api/report?year=2026&ledger=0` | báo cáo hợp nhất (meta, book_statement, programs, pivot, savings, reconciliation) |
| `GET /api/categories`, `GET /api/periods` | danh mục, kỳ |
| `POST /api/quit` | tắt ứng dụng (admin) |

Mọi endpoint (trừ `/api/login`, `/api/health`) yêu cầu cookie phiên hoặc Bearer token; sai/hết hạn → `401`.
Nếu tài khoản còn dùng mật khẩu tạm (lần đăng nhập đầu), API dữ liệu trả `403` với
`{"action":"change_password"}` cho tới khi đổi mật khẩu — đổi qua giao diện tại `/profile`.

## 9. Cấu trúc mã nguồn

```
app/
├── cmd/congdoan/
│   ├── main.go              # app (desktop) | serve | import | ledger | report | doctor
│   ├── paths.go             # vị trí exe/data, mở browser, dò cổng, single-instance, log
│   ├── bootstrap.go         # tạo admin đầu tiên + admin-password.txt
│   ├── mode_desktop.go      # build tag "desktop": không console
│   ├── mode_console.go      # build thường: log ra stderr
│   └── msgbox_windows.go    # hộp thoại lỗi native cho bản GUI
├── internal/auth/           # PBKDF2, TOTP (RFC 6238), JWT HS256, mã dự phòng
├── internal/xlsx/           # đọc .xlsx (zip+XML) và .xls (BIFF8 qua xlsReader), giải mã Windows-1258
├── internal/vn/             # bỏ dấu tiếng Việt để so khớp nhãn/tên sheet
├── internal/importer/       # đọc sổ tháng (.xlsx + .xls), khôi phục dòng tổng bằng công thức
├── internal/store/          # schema, CRUD, tổng hợp, đối chiếu, BCTC, users/settings/audit
├── internal/web/            # router + handler HTML/API/CSV, auth middleware, view-model, SVG chart
├── tests/                   # auth_flow.py (RBAC/MFA), ip_allowlist_test.py, xls_ui_test.py
├── build.ps1 / build.cmd    # build cả 2 exe vào dist\
└── .github/workflows/go-win-build.yml
```

## 10. Mô hình dữ liệu (SQLite)

| Bảng | Vai trò |
|---|---|
| `periods` | mỗi kỳ: tệp nguồn, số dư đầu/cuối, tổng thu/chi, nộp cấp trên, số dòng, `origin` (excel/app), `status` (open/locked) |
| `transactions` | từng dòng chi tiết (nguồn `import`/`manual`) + `doc_date`, `doc_no` (ngày & số chứng từ) |
| `summary_lines` | sổ quỹ theo 16 dòng chuẩn của BCTC |
| `balance_items` | cơ cấu số dư (tiết kiệm / không kỳ hạn / tiền mặt) |
| `deposits` | sổ tiền gửi kỳ hạn + lãi |
| `categories` | 21 nhóm hoạt động (cờ `gift` = chăm lo đoàn viên) |
| `users` | tài khoản: vai trò, hash mật khẩu, TOTP, mã dự phòng, `token_version`, khoá |
| `settings` | `jwt_secret`, `ledgers_dir`, `ip_allowlist`, `ip_allowlist_enabled`, cờ thông báo lần đầu |
| `audit_log` | nhật ký bảo mật |
| `import_log` | lịch sử nhập sổ |

* **Sổ quỹ** (`summary_lines`) là số liệu chính thức cho BCTC; **chi tiết** (`transactions`) dùng phân tích.
  Chênh lệch hiển thị ở mục “Đối chiếu” — dữ liệu hiện tại khớp 100%.
* Cột **Lũy kế năm** đúng bản chất: dòng phát sinh cộng dồn, dòng số dư lấy giá trị tương ứng
  ⇒ `Tổng cộng (I) − Tổng cộng (II) = Số dư cuối kỳ`.
* Số tiền lưu bằng đồng (INTEGER) — không sai số làm tròn.

## 11. Vận hành & an toàn

* **Sao lưu**: dừng ứng dụng rồi sao chép `data\congdoan.db` (kèm `-wal`, `-shm`).
  Tệp này chứa cả tài khoản và khoá ký JWT — cần bảo vệ như dữ liệu nội bộ.
* **Quên mật khẩu admin**: dùng `congdoan-cli.exe` trên máy chủ (có quyền truy cập tệp CSDL) —
  xoá tài khoản admin rồi khởi động lại để tạo lại, hoặc đặt `-admin-pass` khi CSDL chưa có người dùng.
  Sau khi dùng, xoá `data\admin-password.txt`.
* Nhật ký: `data\congdoan.log` (xoay vòng khi > 4 MB → `.log.1`).
* Sổ tháng vẫn là nguồn gốc; ứng dụng không sửa tệp Excel.

## 12. Bỏ Excel từ 01/2027 (nhập liệu hoàn toàn trên app)

Kế hoạch đầy đủ: **[docs/PLAN-2027-NO-EXCEL.md](docs/PLAN-2027-NO-EXCEL.md)** — mục tiêu, mô hình dữ liệu,
lộ trình P1→P3, checklist cắt Excel, rủi ro.

Đã có trong bản này (**P1**):

* Kỳ `origin=app` ⇒ **sổ quỹ tự tính**: cộng thu/chi, tổng (I)/(II), số dư cuối kỳ; 4 sổ chi
  lấy tổng từ bút toán thay vì gõ tay.
* **Tạo kỳ sau** bằng một nút: số dư đầu kỳ = số dư cuối kỳ trước, khung 16 dòng sổ quỹ có sẵn.
* **Nhập nhanh** từng dòng và **dán nhiều dòng** (`nội dung | bộ phận | số tiền [| ngày CT | số CT]`),
  dán trực tiếp từ Excel; dòng sai bị từ chối cả lô kèm lý do.
* **Cơ cấu số dư** (tiết kiệm / không kỳ hạn / tiền mặt) + **cảnh báo lệch** so với sổ quỹ.
* **Khoá sổ** (admin) chặn mọi thay đổi kể cả qua API; mở khoá phải có lý do, ghi audit.
* Kỳ cũ `origin=excel` **giữ nguyên** số liệu gốc, không bị tính lại.

## 13. Triển khai như server (Docker / systemd)

Dùng khi nhiều người (kế toán + chỉ xem + quản trị) truy cập **một** CSDL qua LAN,
thay vì mỗi máy một bản. Bản server là **console build cho Linux** (không có GUI/cửa sổ).

### Docker (khuyến nghị)

```bash
docker compose up -d --build          # image distroless, chạy user non-root (uid 65532)
docker compose logs -f
docker compose down
```

Hoặc không dùng compose:

```bash
docker build -t congdoan-cfc .
docker run -d --name congdoan --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v congdoan-data:/data \
  -v /srv/congdoan/so-thang:/ledgers:ro \
  congdoan-cfc
```

* Image: `gcr.io/distroless/static-debian12:nonroot` — **không shell, không libc, ~15 MB**, đa kiến trúc:
  `docker buildx build --platform linux/amd64,linux/arm64 -t congdoan-cfc .`
* `/data` = volume chứa `congdoan.db` + log + `admin-password.txt`; `/ledgers` = sổ tháng (read-only).
* Healthcheck của image gọi `congdoan healthcheck -port 8080` (không cần curl vì distroless không có).
* Log đi ra **stderr** ⇒ xem bằng `docker logs`; đồng thời ghi `<data>/congdoan.log`.
* `docker stop` / `SIGTERM` được xử lý **tắt an toàn** (đóng HTTP server + SQLite).
* Mặc định chỉ publish `127.0.0.1:8080`. Muốn LAN: đổi thành `"8080:8080"`.

### Lần chạy đầu & tài khoản

```bash
docker compose exec congdoan cat /data/admin-password.txt    # mật khẩu admin tạm
# hoặc đặt sẵn mật khẩu:
docker compose run --rm congdoan passwd -user admin -password "MatKhauManh!2026"
```

Tạo tài khoản cho đồng nghiệp:

```bash
docker compose exec congdoan /app/congdoan passwd -list
docker compose exec congdoan /app/congdoan passwd -user ketoan -password "..." -role accountant
```

### ⚠ Whitelist IP khi chạy trong container

Trong Docker, IP client nhìn thấy là **IP gateway** (`172.17.0.1`, `192.168.65.1`…) chứ không phải IP
máy thật, nên danh sách IP trong *Cài đặt* sẽ không phân biệt được người dùng. Chọn một trong hai:

1. **Dùng host network** (Linux): bỏ block `ports`, thêm `network_mode: host` — khi đó app thấy IP thật.
2. **Để reverse proxy làm việc chặn IP** (Caddy/Nginx/Traefik) và chỉ publish `127.0.0.1:8080`.
   Ứng dụng **không tin** `X-Forwarded-For`, nên đừng dựa vào header đó.

### TLS + tên miền (khuyến nghị cho LAN)

Ứng dụng chỉ chạy HTTP, hãy đặt sau reverse proxy có TLS:

```caddy
# Caddyfile
congdoan.noibo.example {
    reverse_proxy 127.0.0.1:8080
}
```

### systemd (không dùng Docker)

```ini
# /etc/systemd/system/congdoan.service
[Unit]
Description=CongDoan-CFC
After=network.target

[Service]
User=congdoan
ExecStart=/opt/congdoan/congdoan serve -bind 0.0.0.0 -port 8080 \
  -data /var/lib/congdoan -ledgers /srv/congdoan/so-thang -no-browser
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/congdoan
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

Build binary Linux:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o congdoan ./cmd/congdoan
```

### So sánh nhanh

| | Binary desktop | Docker server |
|---|---|---|
| Cài đặt | chép 1 tệp, nhấp đôi | Docker + compose |
| Số người dùng | 1 máy / 1 CSDL | nhiều người, 1 CSDL |
| IP thật cho whitelist | ✓ | chỉ khi host network / proxy |
| Tự mở trình duyệt, không console | ✓ | — (chỉ web) |
| Cập nhật | thay tệp .exe | `docker compose up -d --build` |
