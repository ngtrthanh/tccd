Thư mục sổ tháng cho Docker (mount read-only vào /ledgers)
=========================================================

Đặt các tệp sổ tháng vào đây, hoặc trỏ compose sang thư mục khác bằng biến
CONGDOAN_LEDGERS trong .env (xem .env.example).

Tên tệp được hỗ trợ
-------------------
  2026-Nov.xlsx     2026-11.xlsx     11-2026.xlsx
  2026_Mar.xlsx     (tệp .xls cũ: 1701.xls — kỳ đọc từ ô "Tháng 01-2017")

Sau khi thêm tệp:
  docker compose restart        (hoặc bấm "Quét & nhập" trong trang Nhập sổ)

Lưu ý
-----
* Container chạy bằng user không phải root (uid 65532). Với bind mount từ máy
  chủ, cần đảm bảo user này đọc được tệp:  sudo chmod -R a+r /srv/.../so-thang
* Sổ tháng chỉ được ĐỌC; mọi dữ liệu nhập nằm trong volume `congdoan-data`
  (SQLite), không ghi ngược lại tệp Excel.
