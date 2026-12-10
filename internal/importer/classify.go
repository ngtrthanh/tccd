package importer

import "strings"

// ClassifyVisit maps a "Thăm hỏi" line to a category code.
func ClassifyVisit(desc string) string {
	d := strings.ToLower(desc)
	switch {
	case strings.Contains(d, "viếng"), strings.Contains(d, "đám tang"):
		return "condolence_visit"
	case strings.Contains(d, "nghỉ hưu"):
		return "retirement_gift"
	case strings.Contains(d, "trợ cấp"), strings.Contains(d, "khó khăn"),
		strings.Contains(d, "tngt"), strings.Contains(d, "tai nạn"), strings.Contains(d, "đặc biệt"):
		return "special_support"
	case strings.Contains(d, "sinh con"):
		return "birth_congratulation"
	case strings.Contains(d, "đám cưới"), strings.Contains(d, "kết hôn"):
		return "wedding_congratulation"
	case strings.Contains(d, "phẫu thuật"):
		return "surgery_support"
	case strings.Contains(d, "nằm viện"), strings.Contains(d, "ốm"),
		strings.Contains(d, "điều trị"), strings.Contains(d, "bệnh"):
		return "illness_visit"
	default:
		return "general_support"
	}
}

// ClassifyMovement maps a "HĐ phong trào" line to a category code.
func ClassifyMovement(desc string) string {
	d := strings.ToLower(desc)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(d, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("du lịch", "tour", "onsen", "nghỉ dưỡng", "tắm khoáng"):
		return "tourism"
	case has("thể thao", "clb", "kéo co", "huấn luyện viên", "tập luyện", "ngày hội thể thao", "giải thưởng"):
		return "sports"
	case has("lì xì", "quà", "8/3", "20/10", "1/6", "giỗ tổ", "27/7", "tết", "học bổng", "pnvn", "liệt sĩ"):
		return "holiday_gifts"
	case has("cá giống", "cây xanh", "trồng cây", "lưới", "ao ", "môi trường"):
		return "community"
	case has("khối thi đua", "băng zôn", "băng-rôn", "băng rôn", "hoa", "tiếp khách",
		"giao lưu", "in lịch", "nghệ thuật", "tuyên truyền", "quân đội"):
		return "external_pr"
	default:
		return "other_movement"
	}
}

// ClassifyAdmin maps a "Hành chính" line to a category code.
func ClassifyAdmin(desc string) string {
	d := strings.ToLower(desc)
	switch {
	case strings.Contains(d, "điện thoại"):
		return "phone_support"
	case strings.Contains(d, "phụ cấp"), strings.Contains(d, "họp"), strings.Contains(d, "bồi dưỡng"):
		return "meeting_allowance"
	case strings.Contains(d, "băng"):
		return "propaganda"
	default:
		return "other_admin"
	}
}

// ClassifyOther maps a "Chi khác" line to a category code.
func ClassifyOther(desc string) string {
	d := strings.ToLower(desc)
	switch {
	case strings.Contains(d, "ngân hàng"), strings.Contains(d, "chuyển tiền"):
		return "bank_fees"
	case strings.Contains(d, "viếng"), strings.Contains(d, "đám tang"):
		return "external_condolence"
	case strings.Contains(d, "tiếp khách"), strings.Contains(d, "quà"):
		return "external_relations"
	default:
		return "other"
	}
}

// ClassifyBySection dispatches to the classifier of the ledger section.
func ClassifyBySection(section, desc string) string {
	switch section {
	case "Thăm hỏi":
		return ClassifyVisit(desc)
	case "HĐ phong trào":
		return ClassifyMovement(desc)
	case "Hành chính":
		return ClassifyAdmin(desc)
	case "Chi khác":
		return ClassifyOther(desc)
	}
	return "other"
}
