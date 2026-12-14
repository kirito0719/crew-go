// Package jsonnum 按十进制原文判断工具参数的整数性，避免先转浮点丢失精度。
package jsonnum

import (
	"encoding/json"
	"strconv"
	"strings"
)

// parts 将合法 JSON 数字的绝对值拆成有效数字和应补的尾零数。小数返回 false。
// 不按外部指数分配空间，超出 int 边界的指数只用于和尾数长度比较。
func parts(n json.Number) (string, int, bool) {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(string(n)), "e")
	whole, fraction, _ := strings.Cut(strings.TrimPrefix(mantissa, "-"), ".")
	digits := strings.TrimRight(whole+fraction, "0")
	if digits == "" {
		return "0", 0, true
	}
	shift := 0
	if exponent != "" {
		// Atoi 发生范围溢出时会返回饱和值。
		shift, _ = strconv.Atoi(exponent)
	}
	minShift := len(digits) - len(whole)
	if shift < minShift {
		return "", 0, false
	}
	// 即使 shift 为 MaxInt，也只需区分不超过 19 位和已超出 int 范围。
	return strings.TrimLeft(digits, "0"), min(shift, minShift+20) - minShift, true
}

// IsInteger 判断已解码的 JSON 数字是否精确等于整数，不限制整数范围。
func IsInteger(n json.Number) bool {
	_, _, ok := parts(n)
	return ok
}

// Int 将已解码的整数参数转成 int。小数或超出本机范围时返回 false。
func Int(n json.Number) (int, bool) {
	digits, zeros, ok := parts(n)
	if !ok || len(digits)+zeros > 19 {
		return 0, false
	}
	if strings.HasPrefix(string(n), "-") {
		digits = "-" + digits
	}
	v, err := strconv.Atoi(digits + strings.Repeat("0", zeros))
	return v, err == nil
}
