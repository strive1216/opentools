// Package index 提供应用索引与搜索功能。
// 负责扫描系统应用（Windows 开始菜单 / macOS 与 Linux 的已安装应用）、
// 生成拼音索引、执行搜索匹配。
package index

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/mozillazg/go-pinyin"
	"github.com/xuejike/opentools/internal/store"
)

// Indexer 管理应用索引。
type Indexer struct {
	db     *store.DB
	mu     sync.RWMutex
	apps   []*store.App   // 内存中的应用列表
	counts map[string]int // 使用频次缓存

	// 搜索结果缓存（避免重复计算）
	cacheMu  sync.RWMutex
	cache    map[string][]SearchResult // 查询词 -> 搜索结果
	maxCache int                       // 最大缓存条目数
}

// NewIndexer 创建索引管理器。
func NewIndexer(db *store.DB) *Indexer {
	return &Indexer{
		db:       db,
		counts:   make(map[string]int),
		cache:    make(map[string][]SearchResult),
		maxCache: 100, // 最多缓存 100 个搜索结果
	}
}

// Load 从数据库加载索引到内存。
func (idx *Indexer) Load() error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	apps, err := idx.db.GetAllApps()
	if err != nil {
		return err
	}

	// 确保每个应用都有拼音数据（提前处理，避免搜索时实时生成）
	needSave := false
	for _, app := range apps {
		if app.PinyinFull == "" && app.PinyinFirst == "" && app.Name != "" {
			app.PinyinFull, app.PinyinFirst = generatePinyin(app.Name)
			needSave = true
		}
	}

	idx.apps = apps

	// 如果有新应用缺少拼音，在后台保存到数据库（深拷贝避免与后续修改竞争）
	if needSave {
		snapshot := make([]*store.App, len(apps))
		for i, a := range apps {
			cp := *a
			snapshot[i] = &cp
		}
		go func() {
			if err := idx.db.SaveApps(snapshot); err != nil {
				// 静默失败，不影响主流程
			}
		}()
	}

	counts, err := idx.db.GetAllUsageCounts()
	if err != nil {
		return err
	}
	idx.counts = counts

	// 索引数据变化，清除搜索缓存
	idx.clearCacheLocked()

	return nil
}

// Scan 扫描系统应用并更新索引。
// 在后台运行，完成后自动更新内存索引。
func (idx *Indexer) Scan() error {
	var apps []*store.App
	if runtime.GOOS == "windows" {
		var err error
		if apps, err = scanWindowsApps(); err != nil {
			return err
		}
	} else {
		// macOS / Linux：使用 mygo 的跨平台应用枚举
		// （macOS 枚举 /Applications、/System/Applications、~/Applications
		// 及其子目录下的 .app 包，名称为本地化名称）
		installed, err := mygo.Shell.InstalledApps()
		if err != nil {
			return err
		}
		for _, a := range installed {
			app := &store.App{Path: a.Path, Name: a.Name, ID: a.ID}
			// 提取中文本地化名称作为检索别名（如 WeChat → 微信），
			// 使中文、拼音全拼、首字母均可命中
			if alias := localizedChineseName(a.Path); alias != "" && !strings.EqualFold(alias, a.Name) {
				app.Alias = alias
				app.AliasPinyinFull, app.AliasPinyinFirst = generatePinyin(alias)
			}
			apps = append(apps, app)
		}
	}

	// 生成拼音
	for _, app := range apps {
		app.PinyinFull, app.PinyinFirst = generatePinyin(app.Name)
	}

	// 保存到数据库
	if err := idx.db.SaveApps(apps); err != nil {
		return err
	}

	// 更新内存索引
	return idx.Load()
}

// clearCacheLocked 清除搜索缓存（调用方须持有 idx.mu 写锁）。
func (idx *Indexer) clearCacheLocked() {
	idx.cacheMu.Lock()
	idx.cache = make(map[string][]SearchResult)
	idx.cacheMu.Unlock()
}

// Apps 返回当前内存中的应用列表（只读副本）。
func (idx *Indexer) Apps() []*store.App {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	result := make([]*store.App, len(idx.apps))
	copy(result, idx.apps)
	return result
}

// UsageCount 返回应用的使用次数。
func (idx *Indexer) UsageCount(appPath string) int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.counts[appPath]
}

// IncrementUsage 增加应用使用次数并持久化。
func (idx *Indexer) IncrementUsage(appPath string) error {
	if err := idx.db.IncrementUsage(appPath); err != nil {
		return err
	}
	idx.mu.Lock()
	idx.counts[appPath]++
	idx.mu.Unlock()
	// 使用频次变化影响排序，清除搜索缓存
	idx.clearCacheLocked()
	return nil
}

// scanWindowsApps 扫描 Windows 开始菜单中的应用。
func scanWindowsApps() ([]*store.App, error) {
	var apps []*store.App
	seen := make(map[string]bool)

	// 扫描开始菜单目录
	dirs := []string{
		filepath.Join(os.Getenv("ProgramData"), "Microsoft", "Windows", "Start Menu", "Programs"),
		filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs"),
	}

	for _, dir := range dirs {
		if err := scanDir(dir, &apps, seen); err != nil {
			continue // 某个目录失败不影响其他
		}
	}

	return apps, nil
}

// scanDir 递归扫描目录中的快捷方式。
// 使用 filepath.WalkDir（比 Walk 更高效，不预先读取全部 FileInfo）。
// 按应用名称去重：同一应用在公共/用户开始菜单各有一份快捷方式时只保留一份。
func scanDir(dir string, apps *[]*store.App, seen map[string]bool) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 忽略无法访问的文件
		}
		if d.IsDir() {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".lnk" && ext != ".exe" {
			return nil
		}

		// 提取应用名称（去掉扩展名）
		name := strings.TrimSuffix(filepath.Base(path), ext)

		// 按名称去重（同一应用在公共/用户开始菜单各有一份时只保留一份）
		nameKey := strings.ToLower(name)
		if seen[nameKey] {
			return nil
		}
		seen[nameKey] = true

		*apps = append(*apps, &store.App{
			Path: path,
			Name: name,
			ID:   path,
		})
		return nil
	})
}

// generatePinyin 生成中文名称的拼音全拼和首字母。
func generatePinyin(name string) (full, first string) {
	// 配置拼音
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal
	args.Heteronym = false

	pyResult := pinyin.Pinyin(name, args)
	if len(pyResult) == 0 {
		return "", ""
	}

	var fullParts, firstParts []string
	for _, py := range pyResult {
		if len(py) > 0 {
			p := strings.ToLower(py[0])
			fullParts = append(fullParts, p)
			if len(p) > 0 {
				firstParts = append(firstParts, string(p[0]))
			}
		}
	}

	return strings.Join(fullParts, ""), strings.Join(firstParts, "")
}
