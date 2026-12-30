//go:build darwin

package index

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseDisplayName(t *testing.T) {
	text := `"CFBundleDisplayName" = "微信";
"CFBundleName" = "微信";
"NSCameraUsageDescription" = "允许\"微信\"访问你的摄像头";
`
	if got := parseDisplayName(text); got != "微信" {
		t.Fatalf("parseDisplayName = %q, 期望 微信", got)
	}
}

func TestParseDisplayNameFallbackToBundleName(t *testing.T) {
	text := `"CFBundleName" = "计算器";`
	if got := parseDisplayName(text); got != "计算器" {
		t.Fatalf("parseDisplayName = %q, 期望 计算器", got)
	}
}

func TestParseDisplayNameNotFound(t *testing.T) {
	if got := parseDisplayName(`"OtherKey" = "value";`); got != "" {
		t.Fatalf("parseDisplayName = %q, 期望空串", got)
	}
}

func TestDecodeStringsUTF16LE(t *testing.T) {
	// "微信" 的 UTF-16LE 编码（带 BOM FF FE）
	text := `"CFBundleDisplayName" = "微信";`
	u := utf16.Encode([]rune(text))
	data := []byte{0xFF, 0xFE}
	for _, r := range u {
		data = append(data, byte(r), byte(r>>8))
	}
	got := decodeStrings(data)
	if got != text {
		t.Fatalf("decodeStrings = %q, 期望 %q", got, text)
	}
	if !strings.Contains(parseDisplayName(got), "微信") {
		t.Fatalf("UTF-16 解码后解析失败")
	}
}
