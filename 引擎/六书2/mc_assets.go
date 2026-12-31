package main

// 六书 2.0：Minecraft Java 版 26.1.2 官方资源库（client.jar 直接读取）。
// 支持：方块状态 variants / multipart、模型父子继承、元素旋转、面 UV 旋转、
// 官方 PNG 贴图（动画条带取首帧）打包成 GL 贴图数组、官方中文语言文件。

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const atlasTile = 16

type BakedFace struct {
	V0, V1, V2, V3 [3]float32 // 本地坐标 0..1
	UV0, UV1       [2]float32 // 0..1
	UV2, UV3       [2]float32
	Layer          int
	CullDir        int8 // -1 不剔除；0 下 1 上 2 北 3 南 4 西 5 东
	Dir            int8 // 面朝向，用于方向光照；-1 无方向（植物）
	Shade          bool
	Tint           uint8 // 0 无 1 草 2 树叶 3 水
}

type BakedModel struct {
	Block       string
	Quads       []BakedFace
	IsFullCube  bool
	IsFullOpaque bool
	Translucent bool
	Cutout      bool // 使用镂空（树叶、玻璃、植物）
	Liquid      bool
	Water       bool
	Cross       bool
}

type modelElement struct {
	From     [3]float64 `json:"from"`
	To       [3]float64 `json:"to"`
	Rotation *struct {
		Origin  [3]float64 `json:"origin"`
		Axis    string     `json:"axis"`
		Angle   float64    `json:"angle"`
		Rescale bool       `json:"rescale"`
	} `json:"rotation"`
	Shade *bool                `json:"shade"`
	Faces map[string]modelFace `json:"faces"`
}
type modelFace struct {
	UV        *[4]float64 `json:"uv"`
	Texture   string      `json:"texture"`
	Cullface  string      `json:"cullface"`
	Rotation  float64     `json:"rotation"`
	Tintindex *int        `json:"tintindex"`
}
type rawModelJSON struct {
	Parent   string            `json:"parent"`
	Textures map[string]string `json:"textures"`
	Elements []modelElement    `json:"elements"`
}
type variantJSON struct {
	Model  string  `json:"model"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	UVLock bool    `json:"uvlock"`
}
type blockstateJSON struct {
	Variants  map[string]json.RawMessage `json:"variants"`
	Multipart []struct {
		When  json.RawMessage `json:"when"`
		Apply json.RawMessage `json:"apply"`
	} `json:"multipart"`
}

type AssetLib struct {
	JarPath      string
	BlockNames   []string
	BlockID      map[string]int
	BlockZh      map[string]string
	Blockstates  map[string]json.RawMessage
	Models       map[string]json.RawMessage
	LayerByName  map[string]int
	LayerData    []byte
	LayerCount   int
	LayerW       int
	LayerH       int
	bakedCache   map[string]*BakedModel
	modelCache   map[string]*rawModelJSON
	missingLayer int
	TexturesOK   int
	TexturesFail int
}

func isOpaqueBlockName(n string) bool {
	trans := []string{"leaves", "glass", "water", "lava", "ice", "slime_block", "honey_block",
		"beacon", "spawner", "mob_spawner", "powder_snow", "bubble_column", "barrier", "light",
		"structure_void", "air", "cave_air", "void_air", "portal", "end_portal", "end_gateway",
		"nether_portal", "scaffolding", "tinted_glass"}
	for _, t := range trans {
		if strings.Contains(n, t) {
			return false
		}
	}
	return true
}

func loadAssets(jarPath string) (*AssetLib, error) {
	zr, err := zip.OpenReader(jarPath)
	if err != nil {
		return nil, fmt.Errorf("打不开官方客户端 client.jar：%w", err)
	}
	defer zr.Close()
	a := &AssetLib{
		JarPath:     jarPath,
		BlockID:     map[string]int{},
		BlockZh:     map[string]string{},
		Blockstates: map[string]json.RawMessage{},
		Models:      map[string]json.RawMessage{},
		LayerByName: map[string]int{},
		bakedCache:  map[string]*BakedModel{},
		modelCache:  map[string]*rawModelJSON{},
		LayerW:      atlasTile,
		LayerH:      atlasTile,
		missingLayer: 0,
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	// 1) blockstates 与 models
	for name, f := range files {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		if strings.HasPrefix(name, "assets/minecraft/blockstates/") {
			b, _ := readZipFile(f)
			basename := strings.TrimSuffix(strings.TrimPrefix(name, "assets/minecraft/blockstates/"), ".json")
			a.Blockstates[basename] = json.RawMessage(b)
		} else if strings.HasPrefix(name, "assets/minecraft/models/block/") {
			b, _ := readZipFile(f)
			key := strings.TrimSuffix(strings.TrimPrefix(name, "assets/minecraft/models/"), ".json")
			a.Models[key] = json.RawMessage(b)
		}
	}
	// 方块编号：按 blockstates 文件名排序（0 起）
	for n := range a.Blockstates {
		a.BlockNames = append(a.BlockNames, n)
	}
	sort.Strings(a.BlockNames)
	for i, n := range a.BlockNames {
		a.BlockID[n] = i
	}
	// 2) 官方中文名：语言文件在资源索引里，单独放在 client.jar 同目录的「语言_zh_cn.json」
	var langData []byte
	if f, ok := files["assets/minecraft/lang/zh_cn.json"]; ok {
		langData, _ = readZipFile(f)
	} else if p := filepath.Join(filepath.Dir(jarPath), "语言_zh_cn.json"); p != "" {
		langData, _ = os.ReadFile(p)
	}
	if len(langData) > 0 {
		var m map[string]string
		if json.Unmarshal(langData, &m) == nil {
			for _, n := range a.BlockNames {
				key := "block.minecraft." + n
				if v, ok := m[key]; ok {
					a.BlockZh[n] = v
				} else {
					a.BlockZh[n] = n
				}
			}
			a.BlockZh["tnt"] = "炸药" // 保持纯中文界面，官方缩写 TNT 统一写作炸药
		}
	}
	// 3) 贴图层：方块贴图全收 + 模型引用的 item 贴图
	texPrefix := "assets/minecraft/textures/"
	var blockTex []string
	for name := range files {
		if strings.HasPrefix(name, texPrefix+"block/") && strings.HasSuffix(name, ".png") {
			rel := strings.TrimSuffix(strings.TrimPrefix(name, texPrefix), ".png")
			blockTex = append(blockTex, rel)
		}
	}
	sort.Strings(blockTex)
	reRef := regexp.MustCompile(`"(?:minecraft:)?((?:block|item|entity)/[a-zA-Z0-9_./-]+)"`)
	extra := map[string]bool{}
	for _, raw := range a.Models {
		for _, m := range reRef.FindAllStringSubmatch(string(raw), -1) {
			rel := m[1]
			if strings.HasPrefix(rel, "block/") {
				continue
			}
			if _, ok := files[texPrefix+rel+".png"]; ok {
				extra[rel] = true
			}
		}
	}
	var extraTex []string
	for rel := range extra {
		extraTex = append(extraTex, rel)
	}
	sort.Strings(extraTex)
	allTex := append(blockTex, extraTex...)
	// 层 0 是缺失贴图（紫黑格）
	a.LayerCount = 1 + len(allTex)
	if a.LayerCount > 2048 {
		return nil, fmt.Errorf("贴图数量 %d 超过 GL 贴图数组上限 2048", a.LayerCount)
	}
	a.LayerData = make([]byte, a.LayerCount*atlasTile*atlasTile*4)
	// layer 0：紫黑棋盘
	for y := 0; y < atlasTile; y++ {
		for x := 0; x < atlasTile; x++ {
			i := (y*atlasTile + x) * 4
			if ((x/4)+(y/4))%2 == 0 {
				a.LayerData[i], a.LayerData[i+1], a.LayerData[i+2], a.LayerData[i+3] = 248, 0, 248, 255
			} else {
				a.LayerData[i], a.LayerData[i+1], a.LayerData[i+2], a.LayerData[i+3] = 16, 16, 16, 255
			}
		}
	}
	for idx, rel := range allTex {
		layer := idx + 1
		a.LayerByName[rel] = layer
		f, ok := files[texPrefix+rel+".png"]
		if !ok {
			a.TexturesFail++
			continue
		}
		b, err := readZipFile(f)
		if err != nil {
			a.TexturesFail++
			continue
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			a.TexturesFail++
			continue
		}
		writeTile(a.LayerData, layer, img)
		a.TexturesOK++
	}
	return a, nil
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(rc)
	return buf.Bytes(), err
}

// 把官方 PNG 写入 16×16 的 RGBA 层。动画条带取最上面一帧；其它尺寸最近邻缩放到 16×16。
func writeTile(data []byte, layer int, img image.Image) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	base := layer * atlasTile * atlasTile * 4
	for y := 0; y < atlasTile; y++ {
		var sy int
		if h == atlasTile || (w == atlasTile && h >= atlasTile) {
			sy = y
		} else {
			sy = y * h / atlasTile
		}
		if sy >= h {
			sy = h - 1
		}
		for x := 0; x < atlasTile; x++ {
			var sx int
			if w == atlasTile {
				sx = x
			} else {
				sx = x * w / atlasTile
			}
			if sx >= w {
				sx = w - 1
			}
			r, g, bl, al := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
			i := base + (y*atlasTile+x)*4
			data[i+0] = uint8(r >> 8)
			data[i+1] = uint8(g >> 8)
			data[i+2] = uint8(bl >> 8)
			data[i+3] = uint8(al >> 8)
		}
	}
}

func (a *AssetLib) rawModel(key string) *rawModelJSON {
	if m, ok := a.modelCache[key]; ok {
		return m
	}
	raw, ok := a.Models[key]
	if !ok {
		a.modelCache[key] = nil
		return nil
	}
	var m rawModelJSON
	if json.Unmarshal(raw, &m) != nil {
		a.modelCache[key] = nil
		return nil
	}
	a.modelCache[key] = &m
	return &m
}

func modelKey(ref string) string {
	ref = strings.TrimPrefix(ref, "minecraft:")
	return ref
}

// 合并父模型链，返回子模型覆盖后的贴图变量表与元素列表。
func (a *AssetLib) resolveModel(key string) (map[string]string, []modelElement, bool) {
	tex := map[string]string{}
	var elems []modelElement
	hasElems := false
	ambient := true
	cur := key
	for depth := 0; depth < 16 && cur != ""; depth++ {
		m := a.rawModel(modelKey(cur))
		if m == nil {
			break
		}
		if !hasElems && len(m.Elements) > 0 {
			elems = m.Elements
			hasElems = true
		}
		// 父贴图先放，子贴图覆盖子优先：由于从子往上走，用“未存在才写入”
		for k, v := range m.Textures {
			if _, ok := tex[k]; !ok {
				tex[k] = v
			}
		}
		cur = m.Parent
	}
	return tex, elems, ambient
}

func (a *AssetLib) resolveTextureName(texVar string, textures map[string]string) string {
	cur := texVar
	for i := 0; i < 16; i++ {
		if !strings.HasPrefix(cur, "#") {
			break
		}
		v, ok := textures[strings.TrimPrefix(cur, "#")]
		if !ok {
			return ""
		}
		cur = v
	}
	cur = strings.TrimPrefix(cur, "minecraft:")
	return cur
}

func dirIndex(name string) int8 {
	switch name {
	case "down":
		return 0
	case "up":
		return 1
	case "north":
		return 2
	case "south":
		return 3
	case "west":
		return 4
	case "east":
		return 5
	}
	return -1
}

func dirVec(d int8) [3]float64 {
	switch d {
	case 0:
		return [3]float64{0, -1, 0}
	case 1:
		return [3]float64{0, 1, 0}
	case 2:
		return [3]float64{0, 0, -1}
	case 3:
		return [3]float64{0, 0, 1}
	case 4:
		return [3]float64{-1, 0, 0}
	case 5:
		return [3]float64{1, 0, 0}
	}
	return [3]float64{}
}

func rotPoint(p [3]float64, origin [3]float64, axis string, angleDeg float64) [3]float64 {
	if angleDeg == 0 {
		return p
	}
	x, y, z := p[0]-origin[0], p[1]-origin[1], p[2]-origin[2]
	rad := angleDeg * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	switch axis {
	case "x":
		y, z = y*c-z*s, y*s+z*c
	case "y":
		x, z = x*c+z*s, -x*s+z*c
	case "z":
		x, y = x*c-y*s, x*s+y*c
	}
	return [3]float64{x + origin[0], y + origin[1], z + origin[2]}
}

// Minecraft 面 UV 旋转（顺时针 90° 的倍数）
func rotateFaceUV(uv [4]float64, rot float64) [4]float64 {
	r := int(math.Round(rot/90)) % 4
	if r < 0 {
		r += 4
	}
	u1, v1, u2, v2 := uv[0], uv[1], uv[2], uv[3]
	for i := 0; i < r; i++ {
		// 绕纹理中心 (8,8) 顺时针转 90°：u' = v, v' = 16-u
		u1, v1, u2, v2 = v1, 16-u1, v2, 16-u2
	}
	return [4]float64{u1, v1, u2, v2}
}

func (a *AssetLib) tintKind(block, tex string, tintIdx *int) uint8 {
	if strings.Contains(tex, "water") || block == "water" {
		return 3
	}
	if strings.Contains(tex, "grass_block_top") || strings.Contains(tex, "grass_block_side_overlay") {
		return 1
	}
	if tintIdx == nil {
		return 0
	}
	if block == "grass_block" || strings.Contains(block, "fern") || block == "short_grass" || block == "tall_grass" ||
		strings.Contains(block, "vine") || block == "sugar_cane" || block == "lily_pad" {
		return 1
	}
	if strings.Contains(block, "leaves") {
		return 2
	}
	return 1
}

// bakeQuad 根据元素和面方向生成一个面。
func (a *AssetLib) bakeQuad(block string, e modelElement, dirName string, f modelFace, texMap map[string]string, rotX, rotY float64) (BakedFace, bool) {
	var q BakedFace
	di := dirIndex(dirName)
	if di < 0 {
		return q, false
	}
	texName := a.resolveTextureName(f.Texture, texMap)
	if texName == "" {
		return q, false
	}
	layer, ok := a.LayerByName[texName]
	if !ok {
		layer = a.missingLayer
	}
	uv := [4]float64{0, 0, 16, 16}
	if f.UV != nil {
		uv = *f.UV
	}
	uv = rotateFaceUV(uv, f.Rotation)
	x1, y1, z1 := e.From[0], e.From[1], e.From[2]
	x2, y2, z2 := e.To[0], e.To[1], e.To[2]
	// 0..16 像素坐标 → 每个面按“左上、左下、右下、右上”给出四个顶点和 uv
	var pts [4][3]float64
	switch di {
	case 0: // down
		pts = [4][3]float64{{x1, y1, z2}, {x1, y1, z1}, {x2, y1, z1}, {x2, y1, z2}}
	case 1: // up
		pts = [4][3]float64{{x1, y2, z1}, {x1, y2, z2}, {x2, y2, z2}, {x2, y2, z1}}
	case 2: // north
		pts = [4][3]float64{{x2, y2, z1}, {x2, y1, z1}, {x1, y1, z1}, {x1, y2, z1}}
	case 3: // south
		pts = [4][3]float64{{x1, y2, z2}, {x1, y1, z2}, {x2, y1, z2}, {x2, y2, z2}}
	case 4: // west
		pts = [4][3]float64{{x1, y2, z1}, {x1, y1, z1}, {x1, y1, z2}, {x1, y2, z2}}
	case 5: // east
		pts = [4][3]float64{{x2, y2, z2}, {x2, y1, z2}, {x2, y1, z1}, {x2, y2, z1}}
	}
	// 元素旋转
	if e.Rotation != nil && e.Rotation.Angle != 0 {
		for i := range pts {
			pts[i] = rotPoint(pts[i], e.Rotation.Origin, e.Rotation.Axis, e.Rotation.Angle)
		}
	}
	// 方块状态整体旋转（绕方块中心 (8,8,8)）
	if rotX != 0 || rotY != 0 {
		origin := [3]float64{8, 8, 8}
		for i := range pts {
			if rotX != 0 {
				pts[i] = rotPoint(pts[i], origin, "x", rotX)
			}
			if rotY != 0 {
				pts[i] = rotPoint(pts[i], origin, "y", rotY)
			}
		}
	}
	for i := 0; i < 4; i++ {
		pts[i][0] /= 16
		pts[i][1] /= 16
		pts[i][2] /= 16
	}
	q.V0 = [3]float32{float32(pts[0][0]), float32(pts[0][1]), float32(pts[0][2])}
	q.V1 = [3]float32{float32(pts[1][0]), float32(pts[1][1]), float32(pts[1][2])}
	q.V2 = [3]float32{float32(pts[2][0]), float32(pts[2][1]), float32(pts[2][2])}
	q.V3 = [3]float32{float32(pts[3][0]), float32(pts[3][1]), float32(pts[3][2])}
	q.UV0 = [2]float32{float32(uv[0] / 16), float32(uv[1] / 16)}
	q.UV1 = [2]float32{float32(uv[0] / 16), float32(uv[3] / 16)}
	q.UV2 = [2]float32{float32(uv[2] / 16), float32(uv[3] / 16)}
	q.UV3 = [2]float32{float32(uv[2] / 16), float32(uv[1] / 16)}
	q.Layer = layer
	q.Dir = di
	q.CullDir = -1
	if f.Cullface != "" && rotX == 0 && rotY == 0 && e.Rotation == nil {
		q.CullDir = dirIndex(f.Cullface)
	}
	q.Shade = true
	if e.Shade != nil && !*e.Shade {
		q.Shade = false
	}
	q.Tint = a.tintKind(block, texName, f.Tintindex)
	if !q.Shade && e.Rotation != nil && math.Abs(e.Rotation.Angle-45) < 1 {
		q.Dir = -1 // 交叉植物不做方向阴影
	}
	return q, true
}

// 选默认 variant：按属性匹配 + 常用默认值打分。
func chooseVariantKey(variants map[string]json.RawMessage, props map[string]string) string {
	best := ""
	bestScore := -1e9
	for key := range variants {
		score := 0.0
		ok := true
		if key != "" {
			for _, part := range strings.Split(key, ",") {
				kv := strings.SplitN(part, "=", 2)
				if len(kv) != 2 {
					continue
				}
				k, v := kv[0], kv[1]
				if pv, has := props[k]; has {
					if pv == v {
						score += 30
					} else {
						ok = false
						break
					}
				} else {
					score += defaultPropScore(k, v)
				}
			}
		}
		if ok && score > bestScore {
			best = key
			bestScore = score
		}
	}
	return best
}

func defaultPropScore(k, v string) float64 {
	switch k {
	case "half":
		if v == "bottom" || v == "lower" {
			return 12
		}
		return -8
	case "axis":
		if v == "y" {
			return 10
		}
		return 0
	case "facing":
		switch v {
		case "north":
			return 8
		case "south":
			return 2
		case "east", "west":
			return 1
		}
	case "shape":
		if v == "straight" {
			return 10
		}
		return -4
	case "type":
		if v == "bottom" {
			return 10
		}
		if v == "top" {
			return -4
		}
		return -8
	case "part":
		if v == "bottom" {
			return 8
		}
		if v == "top" {
			return 4
		}
	case "open", "powered", "lit", "extended", "attached", "hanging", "waterlogged", "in_wall",
		"persistent", "berries", "conditional", "locked", "triggered", "occupied", "enabled",
		"snowy", "signal_fire", "up", "down", "eye", "short":
		if v == "false" {
			return 5
		}
		if v == "true" && k == "enabled" {
			return 3
		}
	case "level":
		if v == "0" {
			return 10
		}
		if n, err := strconv.Atoi(v); err == nil {
			return -float64(n) * 0.2
		}
	case "layers":
		if v == "1" {
			return 8
		}
	case "distance":
		if v == "1" {
			return 6
		}
	case "age", "moisture", "power", "stage", "delay":
		if v == "0" {
			return 3
		}
	case "face":
		if v == "floor" {
			return 5
		}
	case "attachment":
		if v == "floor" {
			return 5
		}
	case "hinge":
		if v == "left" {
			return 3
		}
	case "instrument":
		if v == "harp" {
			return 2
		}
	case "thickness":
		if v == "bottom" {
			return 5
		}
	}
	return 0
}

func multipartMatch(when json.RawMessage, props map[string]string) bool {
	if len(when) == 0 {
		return true
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(when, &m) != nil {
		return true
	}
	// 处理 OR / AND 嵌套
	if orRaw, ok := m["OR"]; ok {
		var arr []map[string]json.RawMessage
		if json.Unmarshal(orRaw, &arr) == nil {
			any := false
			for _, sub := range arr {
				b, _ := json.Marshal(sub)
				if multipartMatch(b, props) {
					any = true
					break
				}
			}
			return any
		}
	}
	for k, raw := range m {
		if k == "OR" || k == "AND" {
			continue
		}
		// 期望值：字符串或字符串数组
		var wantOne string
		if json.Unmarshal(raw, &wantOne) == nil {
			pv, ok := props[k]
			if !ok || pv != wantOne {
				return false
			}
			continue
		}
		var wantMany []string
		if json.Unmarshal(raw, &wantMany) == nil {
			pv, ok := props[k]
			if !ok {
				return false
			}
			hit := false
			for _, w := range wantMany {
				if pv == w {
					hit = true
					break
				}
			}
			if !hit {
				return false
			}
			continue
		}
	}
	return true
}

func parseApply(raw json.RawMessage) []variantJSON {
	// 可能是对象或对象数组
	var arr []variantJSON
	if json.Unmarshal(raw, &arr) == nil {
		return arr
	}
	var one variantJSON
	if json.Unmarshal(raw, &one) == nil {
		return []variantJSON{one}
	}
	return nil
}

func (a *AssetLib) BakeState(st *BlockState) *BakedModel {
	if st.Model != nil {
		return st.Model
	}
	key := st.Name + "|" + st.Key
	if m, ok := a.bakedCache[key]; ok {
		st.Model = m
		return m
	}
	bm := a.bakeStateUncached(st)
	a.bakedCache[key] = bm
	st.Model = bm
	return bm
}

func (a *AssetLib) bakeStateUncached(st *BlockState) *BakedModel {
	block := st.Name
	bm := &BakedModel{Block: block}
	if st.IsAir {
		return bm
	}
	// 特殊液体：官方 water.json 没有元素，用官方水贴图生成 14/16 高的水体方块
	if block == "water" || block == "lava" {
		tex := "block/water_still"
		if block == "lava" {
			tex = "block/lava_still"
		}
		layer, ok := a.LayerByName[tex]
		if !ok {
			layer = a.missingLayer
		}
		bm.Liquid = true
		bm.Water = block == "water"
		bm.Translucent = block == "water"
		bm.Cutout = block == "water"
		h := 14.0
		// 用六个面拼一个 1×0.875×1 的盒子；顶面 UV 取满，侧面只取上面 14/16
		addBoxQuads(bm, layer, 0, 0, 0, 16, h, 16, false, true, block)
		return bm
	}
	raw, ok := a.Blockstates[block]
	if !ok {
		return bm
	}
	var bs blockstateJSON
	if json.Unmarshal(raw, &bs) != nil {
		return bm
	}
	var entries []variantJSON
	rotated := false
	if len(bs.Variants) > 0 {
		vk := chooseVariantKey(bs.Variants, st.Props)
		if rawv, ok := bs.Variants[vk]; ok {
			var one variantJSON
			if json.Unmarshal(rawv, &one) == nil && one.Model != "" {
				entries = []variantJSON{one}
			} else {
				var arr []variantJSON
				if json.Unmarshal(rawv, &arr) == nil && len(arr) > 0 {
					entries = []variantJSON{arr[0]}
				}
			}
		}
	} else {
		for _, part := range bs.Multipart {
			if multipartMatch(part.When, st.Props) {
				entries = append(entries, parseApply(part.Apply)...)
			}
		}
	}
	// 树叶、玻璃、植物等标记
	name := block
	bm.Cutout = strings.Contains(name, "leaves") || strings.Contains(name, "glass") || strings.Contains(name, "pane") ||
		strings.Contains(name, "sapling") || strings.Contains(name, "flower") || strings.Contains(name, "tulip") ||
		strings.Contains(name, "orchid") || strings.Contains(name, "allium") || strings.Contains(name, "bluet") ||
		strings.Contains(name, "daisy") || strings.Contains(name, "cornflower") || strings.Contains(name, "lily") ||
		strings.Contains(name, "rose") || strings.Contains(name, "peony") || strings.Contains(name, "lilac") ||
		strings.Contains(name, "grass") && name != "grass_block" || strings.Contains(name, "fern") ||
		strings.Contains(name, "vine") || strings.Contains(name, "rails") || strings.Contains(name, "rail") ||
		strings.Contains(name, "torch") || strings.Contains(name, "coral") || strings.Contains(name, "mushroom") ||
		strings.Contains(name, "wheat") || strings.Contains(name, "crop") || strings.Contains(name, "stem") ||
		strings.Contains(name, "cactus") && false
	bm.Translucent = strings.Contains(name, "ice") || strings.Contains(name, "glass") && !strings.Contains(name, "glass_pane")
	if strings.Contains(name, "slime_block") || strings.Contains(name, "honey_block") {
		bm.Translucent = true
	}
	hasFullCubeElem := false
	for _, ent := range entries {
		mkey := modelKey(ent.Model)
		texMap, elems, _ := a.resolveModel(mkey)
		if len(elems) == 0 {
			continue
		}
		if ent.X != 0 || ent.Y != 0 {
			rotated = true
		}
		for _, e := range elems {
			isFull := e.From[0] <= 0.01 && e.From[1] <= 0.01 && e.From[2] <= 0.01 &&
				e.To[0] >= 15.99 && e.To[1] >= 15.99 && e.To[2] >= 15.99 && e.Rotation == nil
			if isFull {
				hasFullCubeElem = true
			}
			// 按固定方向顺序，保证输出稳定
			for _, dn := range []string{"down", "up", "north", "south", "west", "east"} {
				f, ok := e.Faces[dn]
				if !ok {
					continue
				}
				q, ok := a.bakeQuad(block, e, dn, f, texMap, ent.X, ent.Y)
				if !ok {
					continue
				}
				bm.Quads = append(bm.Quads, q)
			}
		}
	}
	bm.IsFullCube = hasFullCubeElem && len(bm.Quads) >= 6 && !strings.Contains(name, "stairs") && !strings.Contains(name, "slab")
	if rotated {
		// 整体旋转过的模型（原木横放、楼梯朝向等）关闭邻面剔除，避免误剔
		for i := range bm.Quads {
			bm.Quads[i].CullDir = -1
		}
	}
	bm.IsFullOpaque = bm.IsFullCube && isOpaqueBlockName(name) && !bm.Translucent && !bm.Cutout
	// 交叉模型识别：没有 Cullface 面且非满方块
	if !bm.IsFullCube && len(bm.Quads) <= 8 && !strings.Contains(name, "slab") && !strings.Contains(name, "stairs") {
		bm.Cross = false
	}
	return bm
}

// addBoxQuads 生成 0..16 坐标系的盒子六面（水面/熔岩用）。
func addBoxQuads(bm *BakedModel, layer int, x1, y1, z1, x2, y2, z2 float64, lava, water bool, block string) {
	type faceDef struct {
		di   int8
		pts  [4][3]float64
		uv   [4][2]float64
		cull int8
	}
	// uv 像素坐标（纹理 16×16），液体侧面取上部高度比例
	fh := (y2 - y1) / 16.0
	faces := []faceDef{
		{0, [4][3]float64{{x1, y1, z2}, {x1, y1, z1}, {x2, y1, z1}, {x2, y1, z2}}, [4][2]float64{{0, 0}, {0, 1}, {1, 1}, {1, 0}}, 0},
		{1, [4][3]float64{{x1, y2, z1}, {x1, y2, z2}, {x2, y2, z2}, {x2, y2, z1}}, [4][2]float64{{0, 0}, {0, 1}, {1, 1}, {1, 0}}, 1},
		{2, [4][3]float64{{x2, y2, z1}, {x2, y1, z1}, {x1, y1, z1}, {x1, y2, z1}}, [4][2]float64{{0, 0}, {0, fh}, {1, fh}, {1, 0}}, 2},
		{3, [4][3]float64{{x1, y2, z2}, {x1, y1, z2}, {x2, y1, z2}, {x2, y2, z2}}, [4][2]float64{{0, 0}, {0, fh}, {1, fh}, {1, 0}}, 3},
		{4, [4][3]float64{{x1, y2, z1}, {x1, y1, z1}, {x1, y1, z2}, {x1, y2, z2}}, [4][2]float64{{0, 0}, {0, fh}, {1, fh}, {1, 0}}, 4},
		{5, [4][3]float64{{x2, y2, z2}, {x2, y1, z2}, {x2, y1, z1}, {x2, y2, z1}}, [4][2]float64{{0, 0}, {0, fh}, {1, fh}, {1, 0}}, 5},
	}
	for _, f := range faces {
		var q BakedFace
		q.V0 = [3]float32{float32(f.pts[0][0] / 16), float32(f.pts[0][1] / 16), float32(f.pts[0][2] / 16)}
		q.V1 = [3]float32{float32(f.pts[1][0] / 16), float32(f.pts[1][1] / 16), float32(f.pts[1][2] / 16)}
		q.V2 = [3]float32{float32(f.pts[2][0] / 16), float32(f.pts[2][1] / 16), float32(f.pts[2][2] / 16)}
		q.V3 = [3]float32{float32(f.pts[3][0] / 16), float32(f.pts[3][1] / 16), float32(f.pts[3][2] / 16)}
		q.UV0 = [2]float32{float32(f.uv[0][0]), float32(f.uv[0][1])}
		q.UV1 = [2]float32{float32(f.uv[1][0]), float32(f.uv[1][1])}
		q.UV2 = [2]float32{float32(f.uv[2][0]), float32(f.uv[2][1])}
		q.UV3 = [2]float32{float32(f.uv[3][0]), float32(f.uv[3][1])}
		q.Layer = layer
		q.Dir = f.di
		q.CullDir = f.cull
		q.Shade = true
		if water {
			q.Tint = 3
		}
		bm.Quads = append(bm.Quads, q)
	}
}