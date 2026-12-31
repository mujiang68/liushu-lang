package main

// 六书 2.0：Minecraft Java 版 26.1.2 的 NBT / Anvil 存档读取器。
// 它是运行时底层设施（相当于标准库的“存档”模块），游戏规则仍由六书脚本编写。

import (
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------- NBT ----------

type nbtReader struct {
	b []byte
	p int
}

func (r *nbtReader) need(n int) error {
	if n < 0 || r.p+n > len(r.b) {
		return fmt.Errorf("NBT 数据在第 %d 字节处提前结束（需要 %d 字节）", r.p, n)
	}
	return nil
}
func (r *nbtReader) u8() (uint8, error) {
	if err := r.need(1); err != nil {
		return 0, err
	}
	v := r.b[r.p]
	r.p++
	return v, nil
}
func (r *nbtReader) i8() (int8, error) {
	v, err := r.u8()
	return int8(v), err
}
func (r *nbtReader) i16() (int16, error) {
	if err := r.need(2); err != nil {
		return 0, err
	}
	v := int16(binary.BigEndian.Uint16(r.b[r.p:]))
	r.p += 2
	return v, nil
}
func (r *nbtReader) i32() (int32, error) {
	if err := r.need(4); err != nil {
		return 0, err
	}
	v := int32(binary.BigEndian.Uint32(r.b[r.p:]))
	r.p += 4
	return v, nil
}
func (r *nbtReader) i64() (int64, error) {
	if err := r.need(8); err != nil {
		return 0, err
	}
	v := int64(binary.BigEndian.Uint64(r.b[r.p:]))
	r.p += 8
	return v, nil
}
func (r *nbtReader) f32() (float32, error) {
	v, err := r.i32()
	return math.Float32frombits(uint32(v)), err
}
func (r *nbtReader) f64() (float64, error) {
	v, err := r.i64()
	return math.Float64frombits(uint64(v)), err
}
func (r *nbtReader) str() (string, error) {
	n, err := r.i16()
	if err != nil {
		return "", err
	}
	if n < 0 {
		return "", fmt.Errorf("NBT 字符串长度为负")
	}
	if err := r.need(int(n)); err != nil {
		return "", err
	}
	s := string(r.b[r.p : r.p+int(n)])
	r.p += int(n)
	return s, nil
}
func (r *nbtReader) payload(tag byte) (any, error) {
	switch tag {
	case 1:
		return r.i8()
	case 2:
		return r.i16()
	case 3:
		return r.i32()
	case 4:
		return r.i64()
	case 5:
		return r.f32()
	case 6:
		return r.f64()
	case 7:
		n, err := r.i32()
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, fmt.Errorf("NBT 字节数组长度为负")
		}
		if err := r.need(int(n)); err != nil {
			return nil, err
		}
		b := append([]byte(nil), r.b[r.p:r.p+int(n)]...)
		r.p += int(n)
		return b, nil
	case 8:
		return r.str()
	case 9:
		et, err := r.u8()
		if err != nil {
			return nil, err
		}
		n, err := r.i32()
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 1<<24 {
			return nil, fmt.Errorf("NBT 列表长度异常：%d", n)
		}
		out := make([]any, n)
		for i := range out {
			v, err := r.payload(et)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case 10:
		d := map[string]any{}
		for {
			tt, err := r.u8()
			if err != nil {
				return nil, err
			}
			if tt == 0 {
				break
			}
			name, err := r.str()
			if err != nil {
				return nil, err
			}
			v, err := r.payload(tt)
			if err != nil {
				return nil, err
			}
			d[name] = v
		}
		return d, nil
	case 11:
		n, err := r.i32()
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 1<<24 {
			return nil, fmt.Errorf("NBT 整型数组长度异常：%d", n)
		}
		out := make([]int32, n)
		for i := range out {
			v, err := r.i32()
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case 12:
		n, err := r.i32()
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 1<<24 {
			return nil, fmt.Errorf("NBT 长整型数组长度异常：%d", n)
		}
		out := make([]int64, n)
		for i := range out {
			v, err := r.i64()
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case 0:
		return nil, nil
	}
	return nil, fmt.Errorf("未知 NBT 标签类型 %d", tag)
}

func readNBT(data []byte) (map[string]any, error) {
	r := &nbtReader{b: data}
	t, err := r.u8()
	if err != nil {
		return nil, err
	}
	if t == 0 {
		return map[string]any{}, nil
	}
	if _, err := r.str(); err != nil { // 根名字
		return nil, err
	}
	v, err := r.payload(t)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("NBT 根不是复合标签（类型 %d）", t)
	}
	return m, nil
}

// ---------- Anvil 区域 ----------

func decompressChunk(comp byte, data []byte) ([]byte, error) {
	switch comp {
	case 1:
		zr, err := gzip.NewReader(strings.NewReader(string(data)))
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return io.ReadAll(zr)
	case 2:
		zr, err := zlib.NewReader(strings.NewReader(string(data)))
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return io.ReadAll(zr)
	case 3:
		return data, nil
	}
	return nil, fmt.Errorf("未知区块压缩方式 %d", comp)
}

func readRegionFile(path string) (map[[2]int32]map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 8192 {
		return nil, fmt.Errorf("区域文件太小：%s", path)
	}
	out := map[[2]int32]map[string]any{}
	name := filepath.Base(path)
	var rx, rz int32
	if _, err := fmt.Sscanf(name, "r.%d.%d.mca", &rx, &rz); err != nil {
		return nil, fmt.Errorf("区域文件名不对：%s", name)
	}
	for i := 0; i < 1024; i++ {
		loc := binary.BigEndian.Uint32(b[i*4 : i*4+4])
		if loc == 0 {
			continue
		}
		off := int(loc>>8) * 4096
		cnt := int(loc & 0xFF)
		if cnt == 0 || off+4 > len(b) {
			continue
		}
		length := int(binary.BigEndian.Uint32(b[off : off+4]))
		if length < 1 || off+4+length > len(b) {
			continue
		}
		comp := b[off+4]
		raw, err := decompressChunk(comp, b[off+5:off+4+length])
		if err != nil {
			continue
		}
		root, err := readNBT(raw)
		if err != nil {
			continue
		}
		// 坐标用区块自身的 xPos/zPos；没有就从区域头推
		cx := rx*32 + int32(i%32)
		cz := rz*32 + int32(i/32)
		if v, ok := root["xPos"].(int32); ok {
			cx = v
		}
		if v, ok := root["zPos"].(int32); ok {
			cz = v
		}
		out[[2]int32{cx, cz}] = root
	}
	return out, nil
}

// ---------- 26.1.2 世界模型 ----------

type BlockState struct {
	Name   string
	Props  map[string]string
	Key    string
	ID     int
	IsAir  bool
	IsFull bool // 是否整格不透明实心（由资源库判定）
	Model  *BakedModel
}

type Section struct {
	Y    int
	Pal  []*BlockState
	Data []uint16 // 4096, 索引 = y*256 + z*16 + x
}

type Chunk struct {
	CX, CZ int32
	Status string
	Secs   map[int]*Section // section Y（世界 Y>>4）
}

type World struct {
	Root       string
	Chunks     map[[2]int32]*Chunk
	States     map[string]*BlockState
	StateList  []*BlockState
	AirState   *BlockState
	MinSecY    int
	MaxSecY    int
	TotalCells int64
	NonAir     int64
	Statuses   map[string]int
	LoadMS     int64
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
func floorMod(a, b int) int {
	m := a % b
	if m < 0 {
		m += b
	}
	return m
}

func (w *World) internState(name string, props map[string]string) *BlockState {
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	short := strings.TrimPrefix(name, "minecraft:")
	var sb strings.Builder
	sb.WriteString(short)
	if len(props) > 0 {
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		sb.WriteByte('[')
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(k)
			sb.WriteByte('=')
			sb.WriteString(props[k])
		}
		sb.WriteByte(']')
	}
	key := sb.String()
	if st, ok := w.States[key]; ok {
		return st
	}
	st := &BlockState{Name: short, Key: key, Props: props, ID: -1}
	st.IsAir = short == "air" || short == "cave_air" || short == "void_air"
	st.IsFull = isFullOpaqueName(short)
	w.States[key] = st
	w.StateList = append(w.StateList, st)
	return st
}

// 常见整格不透明方块：用于面剔除与 AO。精确判定会在资源库接入后覆盖。
func isFullOpaqueName(n string) bool {
	if strings.Contains(n, "stairs") || strings.Contains(n, "slab") || strings.Contains(n, "fence") ||
		strings.Contains(n, "wall") || strings.Contains(n, "door") || strings.Contains(n, "trapdoor") ||
		strings.Contains(n, "button") || strings.Contains(n, "pressure_plate") || strings.Contains(n, "torch") ||
		strings.Contains(n, "sign") || strings.Contains(n, "banner") || strings.Contains(n, "sapling") ||
		strings.Contains(n, "flower") || strings.Contains(n, "grass") && n != "grass_block" || strings.Contains(n, "fern") ||
		strings.Contains(n, "leaves") || strings.Contains(n, "log") && strings.Contains(n, "stripped") ||
		strings.Contains(n, "water") || strings.Contains(n, "lava") || strings.Contains(n, "glass") ||
		strings.Contains(n, "pane") || strings.Contains(n, "rail") || strings.Contains(n, "carpet") ||
		strings.Contains(n, "snow") || strings.Contains(n, "vine") || strings.Contains(n, "moss_carpet") ||
		strings.Contains(n, "carpet") || strings.Contains(n, "candle") || strings.Contains(n, "bed") ||
		strings.Contains(n, "chest") || strings.Contains(n, "barrel") || strings.Contains(n, "bookshelf") && false {
		return false
	}
	if n == "air" || n == "cave_air" || n == "void_air" || n == "light" || n == "barrier" || n == "structure_void" {
		return false
	}
	return true
}

func (w *World) decodeSection(sec map[string]any) *Section {
	y8, _ := sec["Y"].(int8)
	y := int(y8)
	bs, ok := sec["block_states"].(map[string]any)
	if !ok {
		return nil
	}
	palAny, _ := bs["palette"].([]any)
	if len(palAny) == 0 {
		return nil
	}
	pal := make([]*BlockState, len(palAny))
	for i, pa := range palAny {
		pm, ok := pa.(map[string]any)
		if !ok {
			return nil
		}
		name := "minecraft:air"
		if v, ok := pm["Name"].(string); ok {
			name = v
		}
		props := map[string]string{}
		if pp, ok := pm["Properties"].(map[string]any); ok {
			for k, v := range pp {
				if s, ok := v.(string); ok {
					props[k] = s
				}
			}
		}
		pal[i] = w.internState(name, props)
	}
	data, _ := bs["data"].([]int64)
	s := &Section{Y: y, Pal: pal, Data: make([]uint16, 4096)}
	if len(pal) == 1 || data == nil {
		for i := range s.Data {
			s.Data[i] = 0
		}
	} else {
		bits := 4
		for (1 << bits) < len(pal) {
			bits++
		}
		per := 64 / bits
		mask := uint64((1 << bits) - 1)
		for i := 0; i < 4096; i++ {
			li := i / per
			if li >= len(data) {
				break
			}
			sh := uint((i % per) * bits)
			v := (uint64(data[li]) >> sh) & mask
			if int(v) < len(pal) {
				s.Data[i] = uint16(v)
			}
		}
	}
	return s
}

// 26.1.2 的维度目录结构：world/dimensions/minecraft/overworld/region；也兼容旧式 world/region。
func findRegionDir(root string) (string, error) {
	cands := []string{
		filepath.Join(root, "dimensions", "minecraft", "overworld", "region"),
		filepath.Join(root, "region"),
		root,
	}
	for _, d := range cands {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			if m, _ := filepath.Glob(filepath.Join(d, "*.mca")); len(m) > 0 {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("找不到存档区域目录（试过 world/dimensions/minecraft/overworld/region 与 world/region）")
}

func loadWorld(root string, startMS int64) (*World, error) {
	dir, err := findRegionDir(root)
	if err != nil {
		return nil, err
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.mca"))
	sort.Strings(files)
	w := &World{Root: root, Chunks: map[[2]int32]*Chunk{}, States: map[string]*BlockState{}, Statuses: map[string]int{}}
	w.MinSecY = 0
	w.MaxSecY = -1
	for _, f := range files {
		cm, err := readRegionFile(f)
		if err != nil {
			continue
		}
		for pos, root := range cm {
			xp, _ := root["xPos"].(int32)
			zp, _ := root["zPos"].(int32)
			pos = [2]int32{xp, zp}
			status, _ := root["Status"].(string)
			w.Statuses[status]++
			// 只把完整生成的区块纳入世界；雏形区块（structure_starts 等）不算数
			if status != "" && status != "minecraft:full" {
				continue
			}
			ch := &Chunk{CX: pos[0], CZ: pos[1], Status: status, Secs: map[int]*Section{}}
			if sl, ok := root["sections"].([]any); ok {
				for _, sa := range sl {
					sm, ok := sa.(map[string]any)
					if !ok {
						continue
					}
					s := w.decodeSection(sm)
					if s == nil {
						continue
					}
					ch.Secs[s.Y] = s
					if w.MaxSecY < w.MinSecY || s.Y < w.MinSecY {
						w.MinSecY = s.Y
					}
					if s.Y > w.MaxSecY {
						w.MaxSecY = s.Y
					}
				}
			}
			w.Chunks[pos] = ch
		}
	}
	for _, ch := range w.Chunks {
		for _, sec := range ch.Secs {
			w.TotalCells += 4096
			for _, pi := range sec.Data {
				if !sec.Pal[pi].IsAir {
					w.NonAir++
				}
			}
		}
	}
	w.AirState = w.internState("minecraft:air", nil)
	return w, nil
}

func (w *World) StateAt(x, y, z int) *BlockState {
	cx, cz := floorDiv(x, 16), floorDiv(z, 16)
	ch, ok := w.Chunks[[2]int32{int32(cx), int32(cz)}]
	if !ok {
		return w.AirState
	}
	sy := floorDiv(y, 16)
	sec, ok := ch.Secs[sy]
	if !ok {
		return w.AirState
	}
	ly, lz, lx := floorMod(y, 16), floorMod(z, 16), floorMod(x, 16)
	pi := sec.Data[ly*256+lz*16+lx]
	if int(pi) >= len(sec.Pal) {
		return w.AirState
	}
	return sec.Pal[pi]
}

// TopSolidY 返回该列最高的非空气方块 Y；没有则返回 minY。
func (w *World) TopSolidY(x, z int) int {
	for y := (w.MaxSecY+1)*16 - 1; y >= w.MinSecY*16; y-- {
		if !w.StateAt(x, y, z).IsAir {
			return y
		}
	}
	return w.MinSecY * 16
}

// SetBlock 在内存中修改世界的一个方块。返回是否成功。
func (w *World) SetBlock(x, y, z int, st *BlockState) bool {
	cx, cz := floorDiv(x, 16), floorDiv(z, 16)
	key := [2]int32{int32(cx), int32(cz)}
	ch, ok := w.Chunks[key]
	if !ok {
		return false
	}
	sy := floorDiv(y, 16)
	sec := ch.Secs[sy]
	if sec == nil {
		sec = &Section{Y: sy, Pal: []*BlockState{w.AirState}, Data: make([]uint16, 4096)}
		ch.Secs[sy] = sec
		if sy < w.MinSecY || w.MaxSecY < w.MinSecY {
			w.MinSecY = sy
		}
		if sy > w.MaxSecY {
			w.MaxSecY = sy
		}
	}
	idx := -1
	for i, p := range sec.Pal {
		if p == st {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = len(sec.Pal)
		if idx >= 65536 {
			return false
		}
		sec.Pal = append(sec.Pal, st)
	}
	ly, lz, lx := floorMod(y, 16), floorMod(z, 16), floorMod(x, 16)
	sec.Data[ly*256+lz*16+lx] = uint16(idx)
	return true
}

// IsSolid 返回该位置是否阻挡玩家（完整碰撞的简化版，液体与小型植物不算）。
// IsSolid 判断方块是否阻挡玩家（近似原版碰撞：空气、流体、花草、火把、铁轨、红石线等不阻挡）。
func (w *World) IsSolid(x, y, z int) bool {
	st := w.StateAt(x, y, z)
	if st == nil || st.IsAir {
		return false
	}
	return solidBlockName(st.Name)
}

func solidBlockName(name string) bool {
	n := name
	if i := strings.IndexByte(n, ':'); i >= 0 {
		n = n[i+1:]
	}
	// 精确列出的非阻挡方块
	switch n {
	case "water", "lava", "bubble_column", "flowing_water", "flowing_lava",
		"air", "cave_air", "void_air",
		"short_grass", "tall_grass", "fern", "large_fern", "dead_bush", "seagrass", "tall_seagrass",
		"kelp", "kelp_plant", "sugar_cane", "sweet_berry_bush", "vine", "glow_lichen", "hanging_roots",
		"light", "barrier", "structure_void", "redstone_wire", "repeater", "comparator",
		"tripwire", "tripwire_hook", "lever", "cobweb", "fire", "soul_fire",
		"pink_petals", "wildflowers", "leaf_litter", "torchflower", "torchflower_crop", "pitcher_plant", "pitcher_crop",
		"big_dripleaf_stem", "small_dripleaf", "moss_carpet", "pale_moss_carpet", "pale_hanging_moss":
		return false
	}
	// 后缀列出的非阻挡方块
	for _, suf := range []string{"_sapling", "_tulip", "_flower", "_orchid", "_allium", "_bluet", "_daisy",
		"_cornflower", "_lily", "_rose", "_poppy", "_dandelion", "_mushroom", "_crop", "_stem",
		"_torch", "_lantern", "_rail", "_button", "_pressure_plate", "_sign", "_banner", "_carpet",
		"_candle", "_trapdoor_hanging"} {
		if strings.HasSuffix(n, suf) {
			return false
		}
	}
	if strings.HasSuffix(n, "_grass") && n != "grass_block" {
		return false
	}
	return true
}
