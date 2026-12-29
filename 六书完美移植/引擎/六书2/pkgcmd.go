package main

// ============================================================
// 六书 2.6 包管理器：打包 / 安装 / 包列表 / 移除 / 依赖检查
// 纯 Go 标准库实现；只被 CLI 入口调用，不参与原生编译。
// ============================================================

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// pkgManifestFull 是 六书包.json 的完整结构（含 2.6 新增的「依赖」字段）。
// 与 module.go 里的 pkgManifest 并存：本文件只在包管理命令里使用。
type pkgManifestFull struct {
	Name     string            `json:"名称"`
	Version  string            `json:"版本"`
	Entry    string            `json:"入口"`
	Requires string            `json:"六书"`
	Desc     string            `json:"说明"`
	Deps     map[string]string `json:"依赖"`
}

var pkgNameRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_-]+$`)

// pkgIntercept 由 main.go 的 run() 调用：只认领 2.6 包管理五个子命令，
// 其余命令原样放行（handled=false），不影响旧 CLI 分派。
func pkgIntercept(args []string) (handled bool, code int) {
	switch args[0] {
	case "--打包", "打包":
		return true, cmdPack(args[1:])
	case "--安装", "安装":
		return true, cmdInstall(args[1:])
	case "--包列表", "包列表":
		return true, cmdList()
	case "--移除", "移除":
		return true, cmdRemove(args[1:])
	case "--依赖检查", "依赖检查":
		return true, cmdDepCheck(args[1:])
	}
	return false, 0
}

// ------------------------------------------------------------
// 清单读取与校验
// ------------------------------------------------------------

// readFullManifest 读一个包目录的 六书包.json；文件不存在返回 nil, nil。
func readFullManifest(dir string) (*pkgManifestFull, error) {
	mp := filepath.Join(dir, "六书包.json")
	data, err := os.ReadFile(mp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m pkgManifestFull
	if jerr := json.Unmarshal(data, &m); jerr != nil {
		return nil, fmt.Errorf("六书包.json 格式不对：%s", jerr.Error())
	}
	if m.Entry == "" {
		m.Entry = "主.ls"
	}
	if m.Version == "" {
		m.Version = "0.0.0"
	}
	return &m, nil
}

// validateManifest 校验必填字段、版本号、入口与引擎版本要求。
// 返回中文错误消息（空串表示通过）。
func validateManifest(m *pkgManifestFull, dir string) string {
	if strings.TrimSpace(m.Name) == "" {
		return "六书包.json 里缺少必填字段「名称」"
	}
	if !pkgNameRe.MatchString(m.Name) {
		return fmt.Sprintf("名称「%s」不合法：只能用中英文、数字、下划线、连字符", m.Name)
	}
	if strings.TrimSpace(m.Version) == "" {
		return "六书包.json 里缺少必填字段「版本」"
	}
	if _, ok := parseVersionStr(m.Version); !ok {
		return fmt.Sprintf("版本「%s」不合法：必须是 x.y.z 形式（如 1.2.0）", m.Version)
	}
	entryAbs := filepath.Join(dir, m.Entry)
	if info, err := os.Stat(entryAbs); err != nil || info.IsDir() {
		return fmt.Sprintf("库「%s」的入口「%s」不存在", m.Name, m.Entry)
	}
	if req := strings.TrimSpace(m.Requires); req != "" {
		c, ok := compareVersion(req, LangVersion)
		if !ok {
			return fmt.Sprintf("「六书」版本要求「%s」写得不对（应该像 2.6 这样）", req)
		}
		if c > 0 {
			return fmt.Sprintf("库「%s」要求六书 %s，本引擎是 %s，请升级引擎", m.Name, req, LangVersion)
		}
	}
	return ""
}

// ------------------------------------------------------------
// 依赖约束解析与判定
// ------------------------------------------------------------

type depConstraint struct {
	op  string // >=, >, <=, <, =, ^
	ver string
}

// parseConstraint 解析约束表达式：多个条件空格分隔，如 `>=1.2.0 <2.0.0`；
// 空串等同任意版本。不支持的写法返回中文错误。
func parseConstraint(expr string) ([]depConstraint, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, nil
	}
	var out []depConstraint
	for _, tok := range strings.Fields(expr) {
		op := ""
		for _, p := range []string{">=", "<=", ">", "<", "=", "^"} {
			if strings.HasPrefix(tok, p) {
				op = p
				break
			}
		}
		if op == "" {
			return nil, fmt.Errorf("依赖约束「%s」写法不支持：运算符须为 >=、>、<=、<、=、^ 之一", tok)
		}
		ver := strings.TrimSpace(strings.TrimPrefix(tok, op))
		if _, ok := parseVersionStr(ver); !ok {
			return nil, fmt.Errorf("依赖约束「%s」里的版本号「%s」不合法（应该像 1.2.0）", tok, ver)
		}
		out = append(out, depConstraint{op: op, ver: ver})
	}
	return out, nil
}

// satisfies 判定已装版本 ver 是否满足约束。
func satisfies(ver string, cs []depConstraint) bool {
	for _, c := range cs {
		cmp, ok := compareVersion(ver, c.ver)
		if !ok {
			return false
		}
		switch c.op {
		case "=":
			if cmp != 0 {
				return false
			}
		case ">":
			if cmp <= 0 {
				return false
			}
		case ">=":
			if cmp < 0 {
				return false
			}
		case "<":
			if cmp >= 0 {
				return false
			}
		case "<=":
			if cmp > 0 {
				return false
			}
		case "^":
			// 同主版本且 >=
			pa, _ := parseVersionStr(ver)
			pb, _ := parseVersionStr(c.ver)
			if len(pa) == 0 || len(pb) == 0 || pa[0] != pb[0] || cmp < 0 {
				return false
			}
		}
	}
	return true
}

// searchDirs 汇总包管理命令使用的搜索根：基准目录 + 模块搜索路径。
func searchDirs(baseDir string) []string {
	dirs := searchRoots(baseDir)
	if baseDir != "" {
		dirs = append([]string{baseDir}, dirs...)
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// findInstalledPackage 按包名在搜索根里定位已安装的包目录及其版本。
func findInstalledPackage(name string, baseDir string) (dir string, version string, ok bool) {
	for _, root := range searchDirs(baseDir) {
		cand := filepath.Join(root, name)
		info, err := os.Stat(cand)
		if err != nil || !info.IsDir() {
			continue
		}
		m, merr := readFullManifest(cand)
		if merr != nil || m == nil {
			continue
		}
		if m.Name == "" || m.Name == name {
			return cand, m.Version, true
		}
	}
	return "", "", false
}

// depResult 记录一条依赖检查结果。
type depResult struct {
	name    string
	constr  string
	ok      bool
	version string // 已装版本（缺失时为空）
	reason  string // 缺失 / 版本不满足
}

// checkDeps 逐条核对清单里的依赖；baseDir 为解析基准目录。
func checkDeps(m *pkgManifestFull, baseDir string) []depResult {
	names := make([]string, 0, len(m.Deps))
	for n := range m.Deps {
		names = append(names, n)
	}
	sort.Strings(names)
	var res []depResult
	for _, n := range names {
		expr := strings.TrimSpace(m.Deps[n])
		cs, err := parseConstraint(expr)
		r := depResult{name: n, constr: expr}
		if err != nil {
			r.reason = err.Error()
			res = append(res, r)
			continue
		}
		dir, ver, found := findInstalledPackage(n, baseDir)
		if !found {
			r.reason = "缺失"
			res = append(res, r)
			continue
		}
		r.version = ver
		if satisfies(ver, cs) {
			r.ok = true
		} else {
			r.reason = "版本不满足（当前 v" + ver + "）"
		}
		_ = dir
		res = append(res, r)
	}
	return res
}

// ------------------------------------------------------------
// 1. 打包
// ------------------------------------------------------------

// pkgSkipRel 打包时排除的相对路径组件。
func pkgSkipComponent(comp string) bool {
	if comp == ".git" || comp == "__pycache__" {
		return true
	}
	if strings.HasPrefix(comp, ".") {
		return true
	}
	return false
}

func cmdPack(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "用法：六书 --打包 库目录 [输出.lsu]")
		return 2
	}
	libDir := args[0]
	info, err := os.Stat(libDir)
	if err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "目录「%s」不存在\n", libDir)
		return 1
	}
	m, err := readFullManifest(libDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	if m == nil {
		fmt.Fprintf(os.Stderr, "目录「%s」里没有六书包.json（先运行：六书 --新建库 名字）\n", libDir)
		return 1
	}
	if msg := validateManifest(m, libDir); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}

	// 依赖校验：逐项可解析且版本满足。
	depRes := checkDeps(m, libDir)
	var depBad []string
	for _, r := range depRes {
		if !r.ok {
			depBad = append(depBad, fmt.Sprintf("依赖「%s」（%s）：%s", r.name, r.constr, r.reason))
		}
	}
	if len(depBad) > 0 {
		fmt.Fprintln(os.Stderr, "打包失败：依赖未满足，以下项目需要先安装或升级：")
		for _, b := range depBad {
			fmt.Fprintln(os.Stderr, "  - "+b)
		}
		return 1
	}

	cwd, _ := os.Getwd()
	outPath := ""
	if len(args) >= 2 && strings.TrimSpace(args[1]) != "" {
		outPath = args[1]
	} else {
		outPath = filepath.Join(cwd, fmt.Sprintf("%s-%s.lsu", m.Name, m.Version))
	}
	outAbs, _ := filepath.Abs(outPath)

	// 收集要打包的文件。
	type fileEntry struct{ rel, abs string }
	var files []fileEntry
	var totalBytes int64
	walkErr := filepath.Walk(libDir, func(abs string, fi os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if fi.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(libDir, abs)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		skip := false
		for _, p := range parts[:len(parts)-1] {
			if pkgSkipComponent(p) {
				skip = true
				break
			}
		}
		if skip {
			return nil
		}
		if strings.HasSuffix(rel, ".lsu") {
			return nil
		}
		if abs == outAbs {
			return nil
		}
		files = append(files, fileEntry{rel: filepath.ToSlash(rel), abs: abs})
		totalBytes += fi.Size()
		return nil
	})
	if walkErr != nil {
		fmt.Fprintf(os.Stderr, "打包失败：扫描目录出错：%v\n", walkErr)
		return 1
	}
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "打包失败：目录里没有可打包的文件")
		return 1
	}

	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "打包失败：创建输出目录出错：%v\n", err)
		return 1
	}
	zipFile, err := os.Create(outAbs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "打包失败：%v\n", err)
		return 1
	}
	defer zipFile.Close()

	zw := zip.NewWriter(zipFile)
	for _, f := range files {
		entryName := path.Join(m.Name, f.rel)
		w, zerr := zw.Create(entryName)
		if zerr != nil {
			fmt.Fprintf(os.Stderr, "打包失败：%v\n", zerr)
			return 1
		}
		data, rerr := os.ReadFile(f.abs)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "打包失败：读取 %s 出错：%v\n", f.abs, rerr)
			return 1
		}
		if _, werr := w.Write(data); werr != nil {
			fmt.Fprintf(os.Stderr, "打包失败：%v\n", werr)
			return 1
		}
	}
	if zerr := zw.Close(); zerr != nil {
		fmt.Fprintf(os.Stderr, "打包失败：%v\n", zerr)
		return 1
	}
	zipFile.Close()

	kb := totalBytes / 1024
	if kb == 0 && totalBytes > 0 {
		kb = 1
	}
	fmt.Printf("已打包：%s（%d 个文件，%d KB，版本 v%s）\n", outAbs, len(files), kb, m.Version)
	return 0
}

// ------------------------------------------------------------
// 2. 安装
// ------------------------------------------------------------

// safeZipEntry 校验 zip 条目路径无 zip-slip 风险，返回去掉首段后的相对路径。
func safeZipEntry(name string) (string, error) {
	if filepath.IsAbs(name) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") {
		return "", fmt.Errorf("条目路径是绝对路径：%s", name)
	}
	clean := path.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, `..\`) {
		return "", fmt.Errorf("条目路径越界：%s", name)
	}
	return clean, nil
}

func cmdInstall(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "用法：六书 --安装 包.lsu [目标目录]")
		return 2
	}
	pkgFile := args[0]
	cwd, _ := os.Getwd()
	target := filepath.Join(cwd, "六书库")
	if len(args) >= 2 && strings.TrimSpace(args[1]) != "" {
		target = args[1]
	}

	info, err := os.Stat(pkgFile)
	if err != nil || info.IsDir() {
		fmt.Fprintf(os.Stderr, "安装失败：文件「%s」不存在\n", pkgFile)
		return 1
	}

	zr, err := zip.OpenReader(pkgFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "安装失败：不是有效的包文件（zip 格式损坏）：%v\n", err)
		return 1
	}
	defer zr.Close()

	// 找清单条目：顶层 <前缀>/六书包.json。
	var manifestEntry *zip.File
	for _, f := range zr.File {
		clean, serr := safeZipEntry(f.Name)
		if serr != nil {
			fmt.Fprintf(os.Stderr, "安装失败：%s\n", serr)
			return 1
		}
		parts := strings.Split(clean, "/")
		if len(parts) == 2 && parts[1] == "六书包.json" {
			manifestEntry = f
			break
		}
	}
	if manifestEntry == nil {
		fmt.Fprintln(os.Stderr, "安装失败：包里没有六书包.json")
		return 1
	}

	mr, err := manifestEntry.Open()
	if err != nil {
		fmt.Fprintf(os.Stderr, "安装失败：读取清单出错：%v\n", err)
		return 1
	}
	mdata, _ := io.ReadAll(mr)
	mr.Close()

	var m pkgManifestFull
	if jerr := json.Unmarshal(mdata, &m); jerr != nil {
		fmt.Fprintf(os.Stderr, "安装失败：六书包.json 格式不对：%s\n", jerr.Error())
		return 1
	}
	if m.Entry == "" {
		m.Entry = "主.ls"
	}
	// 校验清单（目录还没解压，入口存在性先记下来，解压后再核对）。
	if strings.TrimSpace(m.Name) == "" {
		fmt.Fprintln(os.Stderr, "安装失败：六书包.json 里缺少必填字段「名称」")
		return 1
	}
	if !pkgNameRe.MatchString(m.Name) {
		fmt.Fprintf(os.Stderr, "安装失败：名称「%s」不合法：只能用中英文、数字、下划线、连字符\n", m.Name)
		return 1
	}
	if _, ok := parseVersionStr(m.Version); !ok {
		fmt.Fprintf(os.Stderr, "安装失败：版本「%s」不合法：必须是 x.y.z 形式（如 1.2.0）\n", m.Version)
		return 1
	}
	if req := strings.TrimSpace(m.Requires); req != "" {
		c, ok := compareVersion(req, LangVersion)
		if !ok {
			fmt.Fprintf(os.Stderr, "安装失败：「六书」版本要求「%s」写得不对\n", req)
			return 1
		}
		if c > 0 {
			fmt.Fprintf(os.Stderr, "安装失败：包「%s」要求六书 %s，本引擎是 %s，请升级引擎\n", m.Name, req, LangVersion)
			return 1
		}
	}

	installDir := filepath.Join(target, m.Name)
	oldVersion := "未知"
	updated := false
	if old, oerr := readFullManifest(installDir); oerr == nil && old != nil {
		oldVersion = old.Version
		updated = true
	} else if _, oerr := os.Stat(installDir); oerr == nil {
		updated = true
	}

	if err := os.MkdirAll(target, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "安装失败：创建目标目录出错：%v\n", err)
		return 1
	}
	if updated {
		if err := os.RemoveAll(installDir); err != nil {
			fmt.Fprintf(os.Stderr, "安装失败：替换旧目录出错：%v\n", err)
			return 1
		}
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "安装失败：创建包目录出错：%v\n", err)
		return 1
	}

	entryRelOK := false
	for _, f := range zr.File {
		clean, serr := safeZipEntry(f.Name)
		if serr != nil {
			fmt.Fprintf(os.Stderr, "安装失败：%s\n", serr)
			return 1
		}
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) < 2 {
			continue // 顶层目录条目
		}
		rel := parts[1]
		dest := filepath.Join(installDir, filepath.FromSlash(rel))
		if f.FileInfo().IsDir() {
			os.MkdirAll(dest, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "安装失败：%v\n", err)
			return 1
		}
		fr, ferr := f.Open()
		if ferr != nil {
			fmt.Fprintf(os.Stderr, "安装失败：%v\n", ferr)
			return 1
		}
		out, werr := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if werr != nil {
			fr.Close()
			fmt.Fprintf(os.Stderr, "安装失败：%v\n", werr)
			return 1
		}
		if _, cerr := io.Copy(out, fr); cerr != nil {
			fr.Close()
			out.Close()
			fmt.Fprintf(os.Stderr, "安装失败：%v\n", cerr)
			return 1
		}
		fr.Close()
		out.Close()
		if rel == m.Entry {
			entryRelOK = true
		}
	}
	if !entryRelOK {
		fmt.Fprintf(os.Stderr, "安装失败：包「%s」的入口「%s」不存在\n", m.Name, m.Entry)
		os.RemoveAll(installDir)
		return 1
	}

	absDir, _ := filepath.Abs(installDir)
	if updated {
		fmt.Printf("已更新：旧版本 v%s → 新版本 v%s（%s）\n", oldVersion, m.Version, absDir)
	} else {
		fmt.Printf("已安装：%s v%s → %s\n", m.Name, m.Version, absDir)
	}

	// 安装后依赖检查：只警告，不报错。
	if len(m.Deps) > 0 {
		for _, r := range checkDeps(&m, target) {
			if !r.ok {
				fmt.Fprintf(os.Stderr, "警告：依赖「%s」（%s）尚未满足：%s；请先安装依赖包\n", r.name, r.constr, r.reason)
			}
		}
	}
	fmt.Printf("用法：引入 \"%s\" 为 %s\n", m.Name, m.Name)
	return 0
}

// ------------------------------------------------------------
// 3. 包列表
// ------------------------------------------------------------

func cmdList() int {
	cwd, _ := os.Getwd()
	type row struct {
		name, version, requires, desc, path string
	}
	var rows []row
	seen := map[string]bool{}

	for _, root := range searchDirs(cwd) {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			cand := filepath.Join(root, e.Name())
			abs, _ := filepath.Abs(cand)
			if seen[abs] {
				continue
			}
			m, merr := readFullManifest(cand)
			if merr != nil || m == nil {
				continue
			}
			seen[abs] = true
			name := m.Name
			if name == "" {
				name = e.Name()
			}
			rows = append(rows, row{name, m.Version, m.Requires, m.Desc, abs})
		}
	}
	if len(rows) == 0 {
		fmt.Println("没有找到已安装的库（可用 六书 --安装 xxx.lsu 安装）")
		return 0
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	fmt.Printf("%-12s %-10s %-6s %-20s %s\n", "名称", "版本", "六书", "说明", "路径")
	for _, r := range rows {
		requires := r.requires
		if requires == "" {
			requires = "-"
		}
		desc := r.desc
		if desc == "" {
			desc = "-"
		}
		fmt.Printf("%-12s %-10s %-6s %-20s %s\n", r.name, "v"+r.version, requires, desc, r.path)
	}
	return 0
}

// ------------------------------------------------------------
// 4. 移除
// ------------------------------------------------------------

func cmdRemove(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "用法：六书 --移除 包名")
		return 2
	}
	name := args[0]
	cwd, _ := os.Getwd()

	var targetDir string
	// 优先 六书库/<包名>，再按搜索根逐个找；当前工作目录本身不作为删除候选，
	// 避免误删开发中、尚未安装的源码目录。
	candidates := []string{filepath.Join(cwd, "六书库", name)}
	for _, root := range searchRoots(cwd) {
		if root == cwd {
			continue
		}
		candidates = append(candidates, filepath.Join(root, name))
	}
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || !info.IsDir() {
			continue
		}
		m, merr := readFullManifest(cand)
		if merr != nil {
			continue
		}
		if m == nil || m.Name == "" || m.Name == name {
			targetDir = cand
			break
		}
	}
	if targetDir == "" {
		fmt.Fprintf(os.Stderr, "没有找到库「%s」\n", name)
		return 1
	}
	if err := os.RemoveAll(targetDir); err != nil {
		fmt.Fprintf(os.Stderr, "移除失败：%v\n", err)
		return 1
	}
	fmt.Printf("已移除：%s（%s）\n", name, targetDir)
	return 0
}

// ------------------------------------------------------------
// 5. 依赖检查
// ------------------------------------------------------------

func cmdDepCheck(args []string) int {
	dir := "."
	if len(args) >= 1 && strings.TrimSpace(args[0]) != "" {
		dir = args[0]
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "目录「%s」不存在\n", dir)
		return 1
	}
	m, err := readFullManifest(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	if m == nil {
		fmt.Fprintf(os.Stderr, "目录「%s」里没有六书包.json\n", dir)
		return 1
	}
	if len(m.Deps) == 0 {
		fmt.Println("没有声明依赖。")
		return 0
	}
	res := checkDeps(m, dir)
	allOK := true
	for _, r := range res {
		if r.ok {
			fmt.Printf("依赖 %s %s → OK（版本 v%s）\n", r.name, r.constr, r.version)
		} else {
			allOK = false
			fmt.Printf("依赖 %s %s → %s\n", r.name, r.constr, r.reason)
		}
	}
	if allOK {
		fmt.Println("依赖检查：全部满足。")
		return 0
	}
	fmt.Println("依赖检查：存在未满足的依赖。")
	return 1
}
