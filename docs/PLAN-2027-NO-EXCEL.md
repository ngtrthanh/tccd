# Kế hoạch: bỏ Excel từ tháng sau — kế toán làm việc hoàn toàn trên ứng dụng

**Ngày lập:** 11/12/2026 · **Áp dụng từ:** kỳ **01/2027** · **Phiên bản app:** ≥ 1.2

---

## 1. Mục tiêu & phạm vi

| Mục tiêu | Cách hiểu |
|---|---|
| **CSDL là sổ gốc** | Từ 01/2027, kế toán nhập trực tiếp trong app; **không** còn tệp `2027-Jan.xlsx` làm nguồn dữ liệu. |
| **Excel chỉ còn là đầu ra** | App xuất BCTC/sổ tháng ra Excel/PDF để gửi cấp trên, in ký — đúng mẫu quen thuộc. |
| **Dữ liệu cũ giữ nguyên** | Các kỳ 2017, 2024-12, 2025, 2026 vẫn đọc từ tệp đã nhập (chế độ `origin=excel`), không sửa. |
| **Không nhập trùng** | Chặn nhập liệu vào kỳ đã khoá; mọi thay đổi có audit. |

## 2. Nguyên tắc thiết kế

1. **Một nguồn số liệu**: thu/chi/số dư đều phát sinh từ bút toán trong app; dòng tổng **tự tính**, không gõ tay.
2. **Sổ quỹ tự cân**: `Tổng (I) = Cộng thu + Số dư đầu kỳ`; `Tổng (II) = Cộng chi + Nộp cấp trên`; `Số dư cuối = Tổng (I) − Tổng (II)`. App luôn tự tính lại sau mỗi lần sửa.
3. **Kỳ đã khoá là bất biến**: muốn sửa phải mở khoá (admin, có lý do, ghi audit).
4. **Nhập nhanh hơn Excel**: dán nhiều dòng, mẫu câu dùng lại, phím Enter, không cần chuột.
5. **Luôn xuất lại được Excel**: nếu cấp trên yêu cầu tệp, app sinh đúng mẫu “Báo cáo quỹ công đoàn”.

## 3. Khoảng trống hiện tại → việc phải làm

| Nghiệp vụ | Hiện trạng (nhập từ Excel) | Yêu cầu khi bỏ Excel | Giai đoạn |
|---|---|---|---|
| Tạo kỳ mới | chỉ có khi import tệp | nút **“Tạo tháng sau”**, tự kế thừa số dư đầu kỳ | **P1** ✅ |
| Thu (kinh phí, đoàn phí, lãi, khác) | đọc từ sheet Tổng hợp | 4 ô nhập + tự tính Cộng thu | **P1** ✅ |
| Chi tiết thu theo đơn vị | — | nhập nhiều dòng thu (đơn vị, số tiền) cộng vào dòng thu | P2 |
| Chi 4 sổ (thăm hỏi, phong trào, hành chính, khác) | import từ 4 sheet | nhập trực tiếp, **tổng sổ tự tính từ bút toán** | **P1** ✅ |
| Phụ cấp cán bộ CĐ | 1 dòng tổng | ô nhập tháng (hoặc bảng chi tiết người/chức danh) | **P1** (ô nhập) / P2 (chi tiết) |
| Nộp cấp trên | 1 dòng tổng | ô nhập + ngày nộp, số chứng từ | **P1** ✅ |
| Số dư (tiết kiệm/không kỳ hạn/tiền mặt) | đọc từ sheet | 3 ô nhập + **kiểm tra** khớp số dư cuối kỳ | **P1** ✅ |
| Khoá sổ tháng | — | nút **Khoá/Mở khoá**, chặn sửa | **P1** ✅ |
| Dán nhiều dòng | — | ô dán `nội dung | bộ phận | số tiền` | **P1** ✅ |
| Chi tiết sổ tiết kiệm (gửi/rút/lãi) | đọc từ sheet | CRUD + tự tính lãi theo ngày | P2 |
| Chứng từ (scan/ảnh/PDF) | ngoài hệ thống | đính kèm vào bút toán, lưu trong `data\files` | P2 |
| Xuất Excel/PDF BCTC | CSV, in trang | sinh `.xlsx` đúng mẫu + PDF ký số | P2 |
| Mẫu câu dùng lại | — | “Mẫu chi thường xuyên”, sao chép từ tháng trước | P2 |
| Duyệt & chốt | — | kế toán nhập → admin duyệt → khoá | P2 |
| Sổ quỹ tiền mặt (thu/chi/ton) | ngoài hệ thống | nhập thu-chi tiền mặt theo ngày | P3 |
| Báo cáo quản trị (theo bộ phận, theo loại) | có | thêm xu hướng nhiều năm, so sánh cùng kỳ | P3 |

## 4. Mô hình dữ liệu bổ sung

```sql
-- kỳ: nguồn gốc + trạng thái
ALTER TABLE periods ADD COLUMN origin TEXT NOT NULL DEFAULT 'excel';  -- excel | app
ALTER TABLE periods ADD COLUMN status TEXT NOT NULL DEFAULT 'open';   -- open | locked
ALTER TABLE periods ADD COLUMN locked_at TEXT;
ALTER TABLE periods ADD COLUMN locked_by TEXT;

-- bút toán: chứng từ
ALTER TABLE transactions ADD COLUMN doc_date TEXT;   -- ngày chứng từ (YYYY-MM-DD)
ALTER TABLE transactions ADD COLUMN doc_no   TEXT;   -- số chứng từ / số phiếu

-- P2: chi tiết thu, đính kèm, mẫu
CREATE TABLE revenues (...);      -- nhiều dòng thu/nhóm, cộng vào summary_lines
CREATE TABLE attachments (...);   -- bút toán ↔ tệp
CREATE TABLE templates (...);     -- mẫu câu nhập nhanh
```

Quy ước quan trọng: **kỳ `origin=app` thì sổ quỹ được TÍNH từ dữ liệu** (thu nhập tay + tổng các bút toán chi + số dư đầu kỳ). Kỳ `origin=excel` giữ nguyên số liệu đã nhập để bảo toàn lịch sử; app không tự tính lại.

## 5. Màn hình kế toán (P1 — đã có trong bản này)

`Sổ tháng → /monthly/{kỳ}` trở thành **bàn làm việc**:

```
┌ Sổ tháng 01/2027 ─────────────────────── [Đang mở] [Tạo tháng sau] [Khoá sổ] ┐
│ Thu trong kỳ:  Kinh phí [____] Đoàn phí [____] Lãi NH [____] Thu khác [____] │
│ Chi phí khác:  Phụ cấp cán bộ CĐ [____]   Nộp cấp trên [____]                │
│ Số dư đầu kỳ (tự động): 980.317.656                                          │
├ Thăm hỏi (12 dòng · 18.800.000) ─────────────────────────────────────────────┤
│ [Thêm nhanh: nội dung | tổ bộ phận | số tiền | ngày CT | số CT] [+ Thêm]     │
│ ▸ bảng các dòng: sửa / xoá                                                    │
│ [Dán nhiều dòng ▾]  nội dung | bộ phận | số tiền                              │
├ HĐ phong trào … Hành chính … Chi khác …                                       │
├ Số dư cuối kỳ: Tiết kiệm [____] Không kỳ hạn [____] Tiền mặt [____]          │
│    Tổng theo sổ: 1.010.000.000 · Nhập tay: 1.010.000.000 · ✓ khớp            │
└──────────────────────────────────────────────────────────────────────────────┘
```

Không cần chuột: `Tab` giữa các ô, `Enter` để lưu dòng nhanh.

## 6. Quy trình & phân quyền

| Bước | Ai | Trạng thái kỳ |
|---|---|---|
| Tạo kỳ (kế thừa số dư) | Kế toán | `open` |
| Nhập thu/chi/số dư, dán nhiều dòng | Kế toán | `open` |
| Tự kiểm tra: đối chiếu sổ ↔ chi tiết, số dư khớp | App (cảnh báo) | `open` |
| Duyệt | Quản trị | `open` → duyệt |
| Khoá sổ | Quản trị | `locked` (chặn mọi thay đổi) |
| Mở khoá (có lý do) | Quản trị | `open` + audit |
| Xuất Excel/PDF gửi cấp trên | Kế toán | bất kỳ |

Chỉ **kế toán** và **quản trị** được ghi; **chỉ xem** chỉ đọc. Mọi thao tác ghi vào `/audit`.

## 7. Lộ trình

### P1 — “Chạy được tháng đầu không cần Excel” (bản này)
- [x] `periods.origin` + `status` (open/locked) + audit khi khoá/mở
- [x] Tạo kỳ mới, **tự kế thừa số dư đầu kỳ** = số dư cuối kỳ trước
- [x] Nhập 4 dòng thu + phụ cấp + nộp cấp trên (tự tính Cộng thu/chi/Tổng/Số dư cuối)
- [x] Nhập chi tiết 4 sổ; **tổng sổ tự tính từ bút toán**
- [x] Nhập nhanh 1 dòng + **dán nhiều dòng** (`nội dung | bộ phận | số tiền [| ngày CT | số CT]`)
- [x] Nhập 3 số dư + **kiểm tra khớp** với số dư cuối kỳ
- [x] Khoá/mở khoá kỳ; chặn sửa khi đã khoá (kể cả API)
- [x] Ngày chứng từ + số chứng từ trên bút toán

### P2 — “Đủ chứng từ & báo cáo” (2–3 tuần)
- Chi tiết thu theo đơn vị (bảng `revenues`), cộng vào dòng thu
- Đính kèm chứng từ (ảnh/PDF) cho từng bút toán
- Xuất `.xlsx` đúng mẫu BCTC + sổ tháng; in PDF
- Mẫu câu dùng lại + “sao chép chi thường xuyên tháng trước”
- Sổ tiết kiệm CRUD + tự tính lãi; đối chiếu lãi ngân hàng
- Luồng duyệt: kế toán gửi → admin duyệt/khoá (thay vì admin tự khoá)

### P3 — “Quản trị & mở rộng” (2–4 tuần)
- Sổ quỹ tiền mặt theo ngày; kiểm kê quỹ
- So sánh nhiều năm, xu hướng, dự toán vs thực hiện
- Phân quyền theo tổ CĐ (kế toán từng bộ phận)
- Đồng bộ nhiều máy (Postgres) nếu cần nhiều người nhập song song

## 8. Chuyển đổi & cắt Excel (cutover)

| Thời điểm | Việc |
|---|---|
| **Tháng 12/2026** | Kỳ Excel cuối cùng. Nhập đủ, khoá sổ 12/2026 sau khi đối chiếu khớp. |
| **Trước 31/12/2026** | Sao lưu `data\congdoan.db`; tạo kỳ 01/2027; kiểm tra số dư đầu kỳ = số dư cuối 12/2026. |
| **01/2027** | Kế toán nhập trực tiếp. **Chạy song song 1 tháng**: vẫn giữ bản Excel nháp để đối chiếu, nhưng số liệu chính thức lấy từ app. |
| **Đầu 02/2027** | Đối chiếu app vs Excel nháp tháng 01: nếu lệch → tìm nguyên nhân (thường do Excel nhập tay sai). Chốt app là chuẩn. |
| **Từ 02/2027** | Không tạo tệp Excel tháng nữa; chỉ **xuất** khi gửi cấp trên. |
| **Định kỳ** | Sao lưu CSDL hằng tuần; lưu trữ bản xuất Excel/PDF theo tháng. |

**Checklist cắt**
- [ ] Tất cả kỳ ≤ 12/2026 đã khoá, đối chiếu 100%
- [ ] Số dư đầu 01/2027 = số dư cuối 12/2026
- [ ] Mỗi kế toán có tài khoản riêng (không dùng chung `admin`)
- [ ] MFA bật cho admin; mật khẩu ≥ 12 ký tự
- [ ] Whitelist IP nếu mở trong LAN
- [ ] Đã sao lưu + đã thử phục hồi từ bản sao lưu
- [ ] Kế toán đã thực hành nhập 1 tháng mẫu (30 phút)

## 9. Rủi ro & giảm thiểu

| Rủi ro | Giảm thiểu |
|---|---|
| Mất dữ liệu | SQLite sao lưu hằng tuần; kỳ đã khoá chỉ đọc; `admin` không xoá được kỳ |
| Kế toán quen Excel, nhập chậm | Dán nhiều dòng, mẫu câu, phím tắt; giữ thói quen “mỗi dòng một nghiệp vụ” |
| Nhập sai rồi khoá | Mở khoá có lý do + audit; bản xuất Excel lưu từng tháng |
| Cấp trên yêu cầu tệp Excel | P2: xuất `.xlsx` đúng mẫu “Báo cáo quỹ công đoàn” |
| Nhiều người nhập cùng lúc | SQLite 1 người ghi tại một thời điểm là đủ cho 1–2 kế toán; nếu đông → P3 Postgres |
| Máy hỏng | Dữ liệu nằm trong `data\congdoan.db` (mang theo/khôi phục dễ); Docker: volume |

## 10. Định nghĩa “hoàn thành” của P1

1. Tạo được kỳ 01/2027 trong app, số dư đầu kỳ tự đúng.
2. Nhập đủ thu/chi/số dư cho một tháng, không mở Excel.
3. Các dòng tổng khớp phép tính; trang BCTC hiển thị đúng, in được.
4. Khoá kỳ → mọi nỗ lực sửa (UI và API) bị từ chối kèm thông báo rõ.
5. `doctor` báo đối chiếu khớp; audit có bản ghi khoá/mở khoá.
6. Bộ test tự động (`tests/`) chạy xanh.
