//go:build darwin

// 中文名称提取：从 .app 包的中文本地化资源读取本地化的显示名称，
// 作为应用的中文检索别名（如 WeChat → 微信）。
// 两种来源（依次尝试）：
//   - 第三方应用常见：<bundle>/Contents/Resources/<lang>.lproj/InfoPlist.strings
//   - 系统应用常见：<bundle>/Contents/Resources/InfoPlist.loctable（二进制 plist）
package index

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"howett.net/plist"
)

// zhLprojLangs 常见中文本地化目录名（新式命名优先）。
var zhLprojLangs = []string{"zh-Hans", "zh_CN", "zh-CN", "zh-Hans-CN"}

// zhLoctableLangs loctable 中的简体中文语言键。
var zhLoctableLangs = []string{"zh-Hans", "zh_CN", "zh-CN"}

// displayNameRe 按 key 生成 InfoPlist.strings 条目匹配表达式。
// 旧式 strings 格式："key" = "value";（值中允许 \" 转义）
func displayNameRe(key string) *regexp.Regexp {
	return regexp.MustCompile(`"` + key + `"\s*=\s*"((?:\\.|[^"\\])*)"`)
}

var displayNameRegexps = []*regexp.Regexp{
	displayNameRe("CFBundleDisplayName"),
	displayNameRe("CFBundleName"),
}

// localizedChineseName 读取应用包的中文本地化显示名称。
// 找不到时返回空串。
func localizedChineseName(appPath string) string {
	res := filepath.Join(appPath, "Contents", "Resources")

	// 1. lproj 目录下的 InfoPlist.strings（第三方应用）
	for _, lang := range zhLprojLangs {
		for _, dir := range []string{res, filepath.Join(appPath, "Contents")} {
			p := filepath.Join(dir, lang+".lproj", "InfoPlist.strings")
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if name := parseDisplayName(decodeStrings(data)); name != "" {
				return name
			}
		}
	}

	// 2. InfoPlist.loctable（系统应用，二进制 plist）
	if data, err := os.ReadFile(filepath.Join(res, "InfoPlist.loctable")); err == nil {
		if name := parseLoctableDisplayName(data); name != "" {
			return name
		}
	}
	return ""
}

// parseDisplayName 从 .strings 文本中提取 CFBundleDisplayName / CFBundleName。
func parseDisplayName(text string) string {
	for _, re := range displayNameRegexps {
		if m := re.FindStringSubmatch(text); m != nil {
			return unescapeStringsValue(m[1])
		}
	}
	return ""
}

// parseLoctableDisplayName 从 InfoPlist.loctable 提取简体中文显示名称。
// loctable 顶层混有版本/索引等非字符串条目，语言子表结构为
// {"CFBundleDisplayName": 名称, ...}，故用通用结构逐层断言。
func parseLoctableDisplayName(data []byte) string {
	var top map[string]any
	if _, err := plist.Unmarshal(data, &top); err != nil {
		return ""
	}
	for _, lang := range zhLoctableLangs {
		entries, ok := top[lang].(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"CFBundleDisplayName", "CFBundleName"} {
			if s, ok := entries[key].(string); ok {
				if name := strings.TrimSpace(s); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

// unescapeStringsValue 还原 .strings 值中的转义字符。
func unescapeStringsValue(s string) string {
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s)
}

// decodeStrings 解码 .strings 文件字节为文本。
// 旧式 strings 文件常为带 BOM 的 UTF-16；无 BOM 时按 UTF-8 处理。
func decodeStrings(data []byte) string {
	switch {
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE:
		return decodeUTF16(data[2:], false) // UTF-16LE
	case len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF:
		return decodeUTF16(data[2:], true) // UTF-16BE
	default:
		return string(data)
	}
}

// decodeUTF16 解码不带 BOM 的 UTF-16 文本。
func decodeUTF16(data []byte, bigEndian bool) string {
	n := len(data) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		if bigEndian {
			u[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
		} else {
			u[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
		}
	}
	return string(utf16.Decode(u))
}
