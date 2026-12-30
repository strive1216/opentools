//go:build !darwin

package index

// localizedChineseName 非 macOS 平台没有 .app 包，无中文本地化名称可提取。
func localizedChineseName(appPath string) string {
	return ""
}
