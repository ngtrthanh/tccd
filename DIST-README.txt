CONGDOAN-CFC — QUẢN LÝ THU CHI & BÁO CÁO TÀI CHÍNH CÔNG ĐOÀN
=============================================================

CHẠY ỨNG DỤNG
-------------
1. Nhấp đôi  CongDoan-CFC.exe
   -> trình duyệt tự mở http://127.0.0.1:8080/
   -> KHÔNG có cửa sổ cmd/console nào hiện ra.

2. ĐĂNG NHẬP
   Lần chạy đầu tiên, ứng dụng tự tạo tài khoản quản trị:
      Tên đăng nhập : admin
      Mật khẩu      : xem trong  data\admin-password.txt
   Ứng dụng sẽ YÊU CẦU ĐỔI MẬT KHẨU ở lần đăng nhập đầu tiên.
   Sau khi đổi, hãy xoá tệp admin-password.txt.

3. TẮT ỨNG DỤNG
   - Bấm "Tắt ứng dụng" ở chân trang (chỉ quản trị), hoặc
   - Task Manager -> kết thúc tiến trình CongDoan-CFC.exe

PHÂN QUYỀN
----------
   admin       Quản trị  : toàn quyền (số liệu, người dùng, nhập sổ, tắt ứng dụng)
   accountant  Kế toán   : thêm/sửa thu chi, sửa sổ quỹ, nhập sổ tháng
   viewer      Chỉ xem   : chỉ tra cứu báo cáo, không sửa dữ liệu

   Quản trị vào  Người dùng  để tạo tài khoản và phân quyền.

XÁC THỰC 2 LỚP (MFA)
--------------------
   Vào  Tài khoản của tôi -> Xác thực 2 lớp -> Thiết lập MFA.
   Quét mã QR bằng Google/Microsoft Authenticator (hoặc 1Password, Authy),
   nhập mã 6 số để bật. Ứng dụng hiện 10 MÃ DỰ PHÒNG — hãy in/lưu an toàn.
   Muốn bắt buộc mọi người dùng: chạy với tham số  -require-mfa

GIỚI HẠN IP (WHITELIST)
------------------------
   Quản trị vào  Cài đặt  ->  Danh sách IP được phép.
   Mỗi dòng một mục, có thể là IP (192.168.16.20) hoặc dải CIDR
   (192.168.16.0/24). Bỏ trống hoặc bỏ chọn "Bật kiểm tra IP" = cho tất cả.

   - Máy cục bộ (127.0.0.1 / ::1) LUÔN được phép để không tự khoá mình.
   - IP ngoài danh sách nhận trang 403 "IP không được phép".
   - Không tin header X-Forwarded-For (không thể giả IP để vượt).
   - Muốn máy khác trong LAN truy cập, chạy ứng dụng với:  -bind 0.0.0.0

   CỨU HỘ khi tự khoá (chạy trên máy chủ):
      congdoan-cli.exe allowlist -show
      congdoan-cli.exe allowlist -add 192.168.16.0/24
      congdoan-cli.exe allowlist -disable
   Thay đổi có hiệu lực sau ~2 giây, không cần khởi động lại.

THƯ MỤC SỔ THÁNG
----------------
   Đang dùng: C:\Users\User\OneDrive - CHINFON\02-CONGDOAN\02-BCTAICHINH

   Đổi thư mục: mở trang "Nhập sổ" -> sửa "Thư mục sổ tháng" -> Lưu thư mục.
   Hoặc:  congdoan-cli.exe ledger -set "D:\SoThang"

   Ứng dụng quét mọi tệp .xlsx VÀ .xls (Excel 97-2003) trong thư mục:
     - tên tệp dạng 2026-Nov.xlsx / 11-2026.xlsx, hoặc
     - ô "Tháng 01-2017" trong sheet Tổng hợp (vd. 1701.xls).
   Với .xls cũ, các dòng tổng lưu bằng công thức sẽ được KHÔI PHỤC
   từ sổ chi tiết (đánh dấu "khôi phục" / dấu · trong báo cáo).
   Báo cáo không phải sổ tháng sẽ bị bỏ qua kèm lý do (không gây lỗi).

CẬP NHẬT SỔ THÁNG MỚI
---------------------
   Cách 1: trang "Nhập sổ" -> bấm "Quét & nhập".
   Cách 2: congdoan-cli.exe import              (chỉ nhập kỳ còn thiếu: -only-missing)
   Lưu ý: nhập lại một kỳ sẽ thay thế các dòng NHẬP TAY của kỳ đó.

DỮ LIỆU
-------
   data\congdoan.db        cơ sở dữ liệu (sao lưu = chép tệp này; chứa cả tài khoản)
   data\congdoan.log       nhật ký hoạt động
   data\admin-password.txt mật khẩu admin tạm (xoá sau khi đổi)
   data\.last-port         cổng đang dùng (nếu 8080 bận)

TÙY CHỌN
--------
   CongDoan-CFC.exe -port 8080 -no-browser
   CongDoan-CFC.exe -data "D:\CongDoan" -ledgers "D:\SoThang"
   CongDoan-CFC.exe -bind 0.0.0.0      (mở trong LAN; mặc định chỉ 127.0.0.1)
   CongDoan-CFC.exe -require-mfa
   CongDoan-CFC.exe -no-auth        (TẮT xác thực - chỉ máy tin cậy)

XUẤT BÁO CÁO JSON (có xác thực)
-------------------------------
   congdoan-cli.exe report -year 2026 -out BaoCao_2026.json
   Hoặc qua API:
     POST /api/login  {"username":"admin","password":"..."}  -> token
     GET  /api/report?year=2026   với header  Authorization: Bearer <token>

KIỂM TRA DỮ LIỆU
----------------
   congdoan-cli.exe doctor
   (danh sách kỳ, tổng thu/chi/số dư, đối chiếu chi tiết với sổ quỹ)

LƯU Ý AN TOÀN
-------------
Ứng dụng mặc định chỉ chạy trên 127.0.0.1 (máy cục bộ). Nếu mở trong LAN
bằng -bind 0.0.0.0, hãy bật whitelist IP trong Cài đặt.
Tệp CSDL chứa tài khoản và khoá ký phiên — cần bảo vệ.
