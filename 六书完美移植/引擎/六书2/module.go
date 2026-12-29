package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ============================================================
// 六书 2.5 模块与库系统：值类型、路径解析、包清单
// ============================================================

// Module 是一个已加载的六书模块（命名空间值）。
type Module struct {
	Name    string
	Path    string            // 绝对路径
	Exports map[string]Value // 公开名字 → 值
	Order   []string          // 导出名按声明/定义顺序
}

// pkgManifest 是包目录里的 六书包.json（字段全部可省略）。
type pkgManifest struct {
	Name     string `json:"名称"`
	Version  string `json:"版本"`
	Entry    string `json:"入口"`
	Requires string `json:"六书"`
	Desc     string `json:"说明"`
}

type resolvedModule struct {
	Abs     string // 入口文件绝对路径
	PkgName string // 展示用模块名
}

// searchRoots 按规格 A3 给出模块搜索根目录顺序。
func searchRoots(baseDir string) []string {
	var roots []string
	if baseDir != "" {
		roots = append(roots, baseDir)
	}
	if env := os.Getenv("六书路径"); env != "" {
		for _, seg := range filepath.SplitList(env) {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			if !filepath.IsAbs(seg) {
				if cwd, err := os.Getwd(); err == nil {
					seg = filepath.Join(cwd, seg)
				}
			}
			roots = append(roots, seg)
		}
	}
	if baseDir != "" {
		roots = append(roots, filepath.Join(baseDir, "六书库"))
	}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, filepath.Join(cwd, "六书库"))
		roots = append(roots, filepath.Join(cwd, "标准库"))
	}
	if exe, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Join(filepath.Dir(exe), "..", "标准库"))
	}
	return roots
}

// readManifest 读并解析包目录的 六书包.json。
func readManifest(dir string) (*pkgManifest, *LSErr) {
	mp := filepath.Join(dir, "六书包.json")
	data, err := os.ReadFile(mp)
	if err != nil {
		return nil, nil // 没有清单，按无清单包目录处理
	}
	var m pkgManifest
	if jerr := json.Unmarshal(data, &m); jerr != nil {
		return nil, &LSErr{Msg: "六书包.json 格式不对：" + jerr.Error()}
	}
	if m.Entry == "" {
		m.Entry = "主.ls"
	}
	if m.Version == "" {
		m.Version = "0.0.0"
	}
	return &m, nil
}

// ============================================================
// 原生编译内嵌模块（2.5）：原生产物把用到的模块源码内嵌进二进制，
// 运行时不依赖磁盘上的 .ls 文件。解释器里这三张表始终是空的。
// ============================================================

var embeddedModuleSrc = map[string]string{}         // 模块入口绝对路径 → 源码
var embeddedModuleByAbs = map[string]resolvedModule{} // 模块入口绝对路径 → 解析结果
var embeddedModuleResolved = map[string]resolvedModule{} // 基准目录+"\x00"+引入路径 → 解析结果

// embeddedLookupResolved 查内嵌的模块解析结果（命中就不用碰磁盘）。
func embeddedLookupResolved(path, baseDir string) (resolvedModule, bool) {
	if len(embeddedModuleResolved) == 0 && len(embeddedModuleByAbs) == 0 {
		return resolvedModule{}, false
	}
	if r, ok := embeddedModuleResolved[baseDir+"\x00"+path]; ok {
		return r, true
	}
	cands := []string{path}
	if !filepath.IsAbs(path) && baseDir != "" {
		cands = append(cands, filepath.Join(baseDir, path))
	}
	for _, c := range cands {
		if r, ok := embeddedModuleByAbs[c]; ok {
			return r, true
		}
		if r, ok := embeddedModuleByAbs[c+".ls"]; ok {
			return r, true
		}
		if abs, err := filepath.Abs(c); err == nil {
			if r, ok := embeddedModuleByAbs[abs]; ok {
				return r, true
			}
			if r, ok := embeddedModuleByAbs[abs+".ls"]; ok {
				return r, true
			}
		}
	}
	return resolvedModule{}, false
}

// readModuleSource 读模块源码：原生编译产物优先用内嵌源码，解释器直接读磁盘。
func readModuleSource(abs string) ([]byte, error) {
	if src, ok := embeddedModuleSrc[abs]; ok {
		return []byte(src), nil
	}
	return os.ReadFile(abs)
}

// resolveModulePath 按规格 A3 在搜索路径里定位模块入口文件。
// 找不到返回带中文消息的 *LSErr。
func resolveModulePath(path, baseDir string) (resolvedModule, *LSErr) {
	if r, ok := embeddedLookupResolved(path, baseDir); ok {
		return r, nil
	}
	var roots []string
	if filepath.IsAbs(path) {
		roots = []string{""}
	} else {
		roots = searchRoots(baseDir)
	}

	var lastManifestErr *LSErr
	for _, root := range roots {
		joined := filepath.Join(root, path)
		if res, lerr, manifestBad := tryModuleCandidate(joined, root == ""); lerr != nil {
			if manifestBad {
				lastManifestErr = lerr
			}
			continue
		} else if res.Abs != "" {
			abs, _ := filepath.Abs(res.Abs)
			res.Abs = abs
			return res, nil
		}
	}
	if lastManifestErr != nil {
		return resolvedModule{}, lastManifestErr
	}
	return resolvedModule{}, &LSErr{Msg: "引入不了「" + path + "」：在当前目录、六书路径、六书库、标准库 里都没找到"}
}

// tryModuleCandidate 在一个根目录下对 path 依次尝试 a~d 四种形态。
// 返回 manifestBad=true 表示清单本身有错（格式不对/版本不兼容/入口缺失），应优先上报。
func tryModuleCandidate(joined string, _ bool) (resolvedModule, *LSErr, bool) {
	info, err := os.Stat(joined)
	if err == nil && !info.IsDir() {
		// a. path 本身是已存在的 .ls 文件
		return resolvedModule{Abs: joined, PkgName: trimLsExt(filepath.Base(joined))}, nil, false
	}
	// b. path + ".ls"
	withExt := joined + ".ls"
	if info2, err2 := os.Stat(withExt); err2 == nil && !info2.IsDir() {
		return resolvedModule{Abs: withExt, PkgName: trimLsExt(filepath.Base(withExt))}, nil, false
	}
	// c/d. path 是目录
	if info == nil || !info.IsDir() {
		return resolvedModule{}, nil, false
	}
	manifest, merr := readManifest(joined)
	if merr != nil {
		return resolvedModule{}, merr, true
	}
	entry := "主.ls"
	pkgName := filepath.Base(joined)
	if manifest != nil {
		if manifest.Entry != "" {
			entry = manifest.Entry
		}
		if manifest.Name != "" {
			pkgName = manifest.Name
		}
		if manifest.Requires != "" {
			if c, ok := compareVersion(manifest.Requires, LangVersion); ok && c > 0 {
				return resolvedModule{}, &LSErr{Msg: "库「" + pkgName + "」要求六书 " + manifest.Requires + "，本引擎是 " + LangVersion}, true
			}
		}
	}
	entryAbs := filepath.Join(joined, entry)
	if einfo, eerr := os.Stat(entryAbs); eerr != nil || einfo.IsDir() {
		return resolvedModule{}, &LSErr{Msg: "库「" + pkgName + "」的入口「" + entry + "」不存在"}, true
	}
	return resolvedModule{Abs: entryAbs, PkgName: pkgName}, nil, false
}

func trimLsExt(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// moduleDefNames 收集模块 AST 顶层定义的名字（供原生编译期导出检查用）。
func moduleTopNames(prog *Block) []string {
	out := map[string]bool{}
	for _, st := range prog.Stmts {
		switch x := st.(type) {
		case *AssignStmt:
			for _, n := range assignNames(x) {
				out[n] = true
			}
		case *FuncDefStmt:
			out[x.Name] = true
		case *ClassDefStmt:
			out[x.Name] = true
		case *InterfaceDefStmt:
			out[x.Name] = true
		case *EnumDefStmt:
			out[x.Name] = true
		case *ImportStmt:
			if x.Alias != "" {
				out[x.Alias] = true
			}
			for _, n := range x.Names {
				out[n] = true
			}
		}
	}
	names := make([]string, 0, len(out))
	for n := range out {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// moduleExportList 从模块 AST 顶层取显式导出名单；空表示默认导出全部非下划线名字。
func moduleExportList(prog *Block) []string {
	var names []string
	for _, st := range prog.Stmts {
		if x, ok := st.(*ExportStmt); ok {
			names = append(names, x.Names...)
		}
	}
	return names
}
