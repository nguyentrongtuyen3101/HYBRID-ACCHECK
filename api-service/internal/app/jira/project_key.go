package jira

import (
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// maxKeyLen: độ dài tối đa của key project Jira (mặc định của Jira Cloud).
const maxKeyLen = 10

// ProjectKeyFor sinh key project Jira từ tên project: bỏ dấu tiếng Việt, tên nhiều từ lấy chữ cái đầu mỗi từ
// ("Quản lý thư viện" → "QLTV"), tên một từ lấy tối đa 10 ký tự đầu ("Hospital" → "HOSPITAL").
// Key đã có (taken) thì thêm số: QLTV2, QLTV3, ... Kết quả luôn hợp lệ: chữ in hoa đứng đầu, 2–10 ký tự.
func ProjectKeyFor(name string, taken func(string) bool) string {
	words := strings.FieldsFunc(fold(name), func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') })
	var base string
	if len(words) >= 2 {
		var b strings.Builder
		for _, w := range words {
			b.WriteByte(w[0])
		}
		base = b.String()
	} else if len(words) == 1 {
		base = words[0]
	}
	base = strings.TrimLeft(base, "0123456789")
	if len(base) > maxKeyLen {
		base = base[:maxKeyLen]
	}
	if len(base) < 2 {
		base = "RS" + base
	}
	if !taken(base) {
		return base
	}
	for n := 2; ; n++ {
		suffix := strconv.Itoa(n)
		k := base
		if len(k)+len(suffix) > maxKeyLen {
			k = k[:maxKeyLen-len(suffix)]
		}
		if k += suffix; !taken(k) {
			return k
		}
	}
}

// fold: chữ in hoa không dấu (Đ/đ → D, các dấu thanh và dấu mũ bị bỏ).
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == 'đ' || r == 'Đ':
			b.WriteByte('D')
		default:
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}
