package main

// kggdec — Kugou KGG(v5) / KGM(v3) 解密器
// 算法移植自开源项目 skxxxkx666/Kugo-Music-Converter (backend/internal/algo/kgg)
// 与 onavcn/kugou-audio-unlock (decrypt_kgm.py)，均为 MIT 协议。
// 仅做本地文件解密，不联网、不改动源文件。

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// ---------------- KGG header magic ----------------
var kgmMagic = [16]byte{
	0x7C, 0xD5, 0x32, 0xEB, 0x86, 0x02, 0x7F, 0x4B,
	0xA8, 0xAF, 0xA6, 0x8E, 0x0F, 0xFF, 0x99, 0x14,
}

// ---------------- TEA (x/crypto/tea 等价实现) ----------------
const teaDelta = 0x9e3779b9

type teaCipher struct {
	k      [4]uint32
	rounds int
}

func newTEA(key []byte, rounds int) (*teaCipher, error) {
	if len(key) != 16 || rounds&1 != 0 {
		return nil, errors.New("bad tea key/rounds")
	}
	return &teaCipher{
		k: [4]uint32{
			binary.BigEndian.Uint32(key[0:4]),
			binary.BigEndian.Uint32(key[4:8]),
			binary.BigEndian.Uint32(key[8:12]),
			binary.BigEndian.Uint32(key[12:16]),
		},
		rounds: rounds,
	}, nil
}

func (t *teaCipher) Decrypt(dst, src []byte) {
	v0 := binary.BigEndian.Uint32(src[0:4])
	v1 := binary.BigEndian.Uint32(src[4:8])
	k0, k1, k2, k3 := t.k[0], t.k[1], t.k[2], t.k[3]
	delta := uint32(teaDelta)
	sum := delta * uint32(t.rounds/2)
	for i := 0; i < t.rounds/2; i++ {
		v1 -= ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
		v0 -= ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		sum -= delta
	}
	binary.BigEndian.PutUint32(dst[0:4], v0)
	binary.BigEndian.PutUint32(dst[4:8], v1)
}

// ---------------- ekey 派生 (移植自 ekey.go) ----------------
const rawKeyPrefixV2 = "QQMusic EncV2,Key:"

var (
	deriveV2Key1 = []byte{
		0x33, 0x38, 0x36, 0x5A, 0x4A, 0x59, 0x21, 0x40,
		0x23, 0x2A, 0x24, 0x25, 0x5E, 0x26, 0x29, 0x28,
	}
	deriveV2Key2 = []byte{
		0x2A, 0x2A, 0x23, 0x21, 0x28, 0x23, 0x24, 0x25,
		0x26, 0x5E, 0x61, 0x31, 0x63, 0x5A, 0x2C, 0x54,
	}
)

func simpleMakeKey(salt byte, length int) []byte {
	keyBuf := make([]byte, length)
	for i := 0; i < length; i++ {
		tmp := math.Tan(float64(salt) + float64(i)*0.1)
		keyBuf[i] = byte(math.Abs(tmp) * 100.0)
	}
	return keyBuf
}

func decryptEkey(ekey string) []byte {
	key, err := deriveKey([]byte(ekey))
	if err != nil {
		return nil
	}
	return key
}

func deriveKey(rawKey []byte) ([]byte, error) {
	rawKeyDec := make([]byte, base64.StdEncoding.DecodedLen(len(rawKey)))
	n, err := base64.StdEncoding.Decode(rawKeyDec, rawKey)
	if err != nil {
		return nil, err
	}
	rawKeyDec = rawKeyDec[:n]
	if strings.HasPrefix(string(rawKeyDec), rawKeyPrefixV2) {
		rawKeyDec, err = deriveKeyV2(rawKeyDec[len(rawKeyPrefixV2):])
		if err != nil {
			return nil, fmt.Errorf("deriveKeyV2: %w", err)
		}
	}
	return deriveKeyV1(rawKeyDec)
}

func deriveKeyV1(rawKeyDec []byte) ([]byte, error) {
	if len(rawKeyDec) < 16 {
		return nil, errors.New("key too short")
	}
	simpleKey := simpleMakeKey(106, 8)
	teaKey := make([]byte, 16)
	for i := 0; i < 8; i++ {
		teaKey[i<<1] = simpleKey[i]
		teaKey[i<<1+1] = rawKeyDec[i]
	}
	rs, err := decryptTencentTea(rawKeyDec[8:], teaKey)
	if err != nil {
		return nil, err
	}
	return append(rawKeyDec[:8:8], rs...), nil
}

func deriveKeyV2(raw []byte) ([]byte, error) {
	buf, err := decryptTencentTea(raw, deriveV2Key1)
	if err != nil {
		return nil, err
	}
	buf, err = decryptTencentTea(buf, deriveV2Key2)
	if err != nil {
		return nil, err
	}
	n, err := base64.StdEncoding.Decode(buf, buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func decryptTencentTea(inBuf []byte, key []byte) ([]byte, error) {
	const saltLen = 2
	const zeroLen = 7
	if len(inBuf)%8 != 0 {
		return nil, errors.New("inBuf size not a multiple of block size")
	}
	if len(inBuf) < 16 {
		return nil, errors.New("inBuf size too small")
	}
	blk, err := newTEA(key, 32)
	if err != nil {
		return nil, err
	}
	destBuf := make([]byte, 8)
	blk.Decrypt(destBuf, inBuf)
	padLen := int(destBuf[0] & 0x7)
	outLen := len(inBuf) - 1 - padLen - saltLen - zeroLen
	if outLen < 0 {
		return nil, errors.New("bad outLen")
	}
	out := make([]byte, outLen)
	ivPrev := make([]byte, 8)
	ivCur := inBuf[:8]
	inBufPos := 8
	destIdx := 1 + padLen
	cryptBlock := func() {
		ivPrev = ivCur
		ivCur = inBuf[inBufPos : inBufPos+8]
		for i := 0; i < 8; i++ {
			destBuf[i] ^= inBuf[inBufPos+i]
		}
		blk.Decrypt(destBuf, destBuf)
		inBufPos += 8
		destIdx = 0
	}
	for i := 1; i <= saltLen; {
		if destIdx < 8 {
			destIdx++
			i++
		} else if destIdx == 8 {
			cryptBlock()
		}
	}
	outPos := 0
	for outPos < outLen {
		if destIdx < 8 {
			out[outPos] = destBuf[destIdx] ^ ivPrev[destIdx]
			destIdx++
			outPos++
		} else if destIdx == 8 {
			cryptBlock()
		}
	}
	for i := 1; i <= zeroLen; i++ {
		if destBuf[destIdx] != ivPrev[destIdx] {
			return nil, errors.New("zero check failed")
		}
		destIdx++
	}
	return out, nil
}

// ---------------- QMC2 (MAP / RC4) ----------------
type qmc2 interface {
	Decrypt(buf []byte, offset uint64)
}

type qmc2Map struct {
	key   []byte
	size  int
	masks []byte
}

func newQMC2Map(key []byte) *qmc2Map {
	k := append([]byte(nil), key...)
	q := &qmc2Map{key: k, size: len(k), masks: make([]byte, 0x8000)}
	for off := range q.masks {
		q.masks[off] = q.getMask(off)
	}
	return q
}

func (q *qmc2Map) getMask(offset int) byte {
	if offset > 0x7FFF {
		offset %= 0x7FFF
	}
	idx := (offset*offset + 71214) % q.size
	v := q.key[idx]
	r := ((byte(idx) & 0x7) + 4) % 8
	return (v << r) | (v >> r)
}

func (q *qmc2Map) Decrypt(buf []byte, offset uint64) {
	const period = uint64(0x7FFF)
	for len(buf) > 0 {
		var maskOffset, chunkSize int
		if offset <= period {
			maskOffset = int(offset)
			chunkSize = int(period-offset) + 1
		} else {
			maskOffset = int(offset % period)
			chunkSize = int(period) - maskOffset
		}
		if chunkSize > len(buf) {
			chunkSize = len(buf)
		}
		for i := 0; i < chunkSize; i++ {
			buf[i] ^= q.masks[maskOffset+i]
		}
		buf = buf[chunkSize:]
		offset += uint64(chunkSize)
	}
}

type qmc2RC4 struct {
	box  []byte
	key  []byte
	hash uint32
	n    int
}

func newQMC2RC4(key []byte) *qmc2RC4 {
	n := len(key)
	c := &qmc2RC4{key: append([]byte(nil), key...), n: n}
	c.box = make([]byte, n)
	for i := 0; i < n; i++ {
		c.box[i] = byte(i)
	}
	j := 0
	for i := 0; i < n; i++ {
		j = (j + int(c.box[i]) + int(c.key[i%n])) % n
		c.box[i], c.box[j] = c.box[j], c.box[i]
	}
	c.hash = 1
	for i := 0; i < n; i++ {
		v := uint32(c.key[i])
		if v == 0 {
			continue
		}
		nh := c.hash * v
		if nh == 0 || nh <= c.hash {
			break
		}
		c.hash = nh
	}
	return c
}

const (
	rc4SegmentSize      = 5120
	rc4FirstSegmentSize = 128
)

func (c *qmc2RC4) Decrypt(buf []byte, offset uint64) {
	off := int(offset)
	toProcess := len(buf)
	processed := 0
	mark := func(p int) bool {
		off += p
		toProcess -= p
		processed += p
		return toProcess == 0
	}
	if off < rc4FirstSegmentSize {
		bs := toProcess
		if bs > rc4FirstSegmentSize-off {
			bs = rc4FirstSegmentSize - off
		}
		for i := 0; i < bs; i++ {
			buf[i] ^= c.key[c.getSegmentSkip(off+i)]
		}
		if mark(bs) {
			return
		}
	}
	box := make([]byte, c.n)
	if off%rc4SegmentSize != 0 {
		bs := toProcess
		if bs > rc4SegmentSize-off%rc4SegmentSize {
			bs = rc4SegmentSize - off%rc4SegmentSize
		}
		c.encASegment(buf[processed:processed+bs], off, box)
		if mark(bs) {
			return
		}
	}
	for toProcess > rc4SegmentSize {
		c.encASegment(buf[processed:processed+rc4SegmentSize], off, box)
		mark(rc4SegmentSize)
	}
	if toProcess > 0 {
		c.encASegment(buf[processed:], off, box)
	}
}

func (c *qmc2RC4) encASegment(buf []byte, offset int, box []byte) {
	copy(box, c.box)
	j, k := 0, 0
	skipLen := (offset % rc4SegmentSize) + c.getSegmentSkip(offset/rc4SegmentSize)
	for i := -skipLen; i < len(buf); i++ {
		j = (j + 1) % c.n
		k = (int(box[j]) + k) % c.n
		box[j], box[k] = box[k], box[j]
		if i >= 0 {
			buf[i] ^= box[(int(box[j])+int(box[k]))%c.n]
		}
	}
}

func (c *qmc2RC4) getSegmentSkip(id int) int {
	seed := int(c.key[id%c.n])
	if seed == 0 {
		return 0
	}
	idx := int64(float64(c.hash) / float64((id+1)*seed) * 100.0)
	return int(idx % int64(c.n))
}

func createQMC2(ekey string) (qmc2, error) {
	key := decryptEkey(ekey)
	if len(key) == 0 {
		return nil, errors.New("invalid ekey")
	}
	if len(key) > 300 {
		return newQMC2RC4(key), nil
	}
	return newQMC2Map(key), nil
}

// ---------------- KGM v3 XOR (移植自 onavcn/kugou-audio-unlock) ----------------
var (
	kgmTable1 = []byte{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 33, 1, 97, 1, 33, 1, 225, 1, 33, 1, 97, 1, 33, 1, 210, 35, 2, 2, 66, 66, 2, 2, 194, 194, 2, 2, 66, 66, 2, 2, 211, 211, 2, 3, 99, 67, 99, 3, 227, 195, 227, 3, 99, 67, 99, 3, 148, 180, 148, 101, 4, 4, 4, 4, 132, 132, 132, 132, 4, 4, 4, 4, 149, 149, 149, 149, 4, 5, 37, 5, 229, 133, 165, 133, 229, 5, 37, 5, 214, 182, 150, 182, 214, 39, 6, 6, 198, 198, 134, 134, 198, 198, 6, 6, 215, 215, 151, 151, 215, 215, 6, 7, 231, 199, 231, 135, 231, 199, 231, 7, 24, 56, 24, 120, 24, 56, 24, 233, 8, 8, 8, 8, 8, 8, 8, 8, 25, 25, 25, 25, 25, 25, 25, 25, 8, 9, 41, 9, 105, 9, 41, 9, 218, 58, 26, 58, 90, 58, 26, 58, 218, 43, 10, 10, 74, 74, 10, 10, 219, 219, 27, 27, 91, 91, 27, 27, 219, 219, 10, 11, 107, 75, 107, 11, 156, 188, 156, 124, 28, 60, 28, 124, 156, 188, 156, 109, 12, 12, 12, 12, 157, 157, 157, 157, 29, 29, 29, 29, 157, 157, 157, 157, 12, 13, 45, 13, 222, 190, 158, 190, 222, 62, 30, 62, 222, 190, 158, 190, 222, 47, 14, 14, 223, 223, 159, 159, 223, 223, 31, 31, 223, 223, 159, 159, 223, 223, 14, 15, 0, 32, 0, 96, 0, 32, 0, 224, 0, 32, 0, 96, 0, 32, 0, 241,
	}
	kgmTable2 = []byte{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 35, 1, 103, 1, 35, 1, 239, 1, 35, 1, 103, 1, 35, 1, 223, 33, 2, 2, 70, 70, 2, 2, 206, 206, 2, 2, 70, 70, 2, 2, 222, 222, 2, 3, 101, 71, 101, 3, 237, 207, 237, 3, 101, 71, 101, 3, 157, 191, 157, 99, 4, 4, 4, 4, 140, 140, 140, 140, 4, 4, 4, 4, 156, 156, 156, 156, 4, 5, 39, 5, 235, 141, 175, 141, 235, 5, 39, 5, 219, 189, 159, 189, 219, 37, 6, 6, 202, 202, 142, 142, 202, 202, 6, 6, 218, 218, 158, 158, 218, 218, 6, 7, 233, 203, 233, 143, 233, 203, 233, 7, 25, 59, 25, 127, 25, 59, 25, 231, 8, 8, 8, 8, 8, 8, 8, 8, 24, 24, 24, 24, 24, 24, 24, 24, 8, 9, 43, 9, 111, 9, 43, 9, 215, 57, 27, 57, 95, 57, 27, 57, 215, 41, 10, 10, 78, 78, 10, 10, 214, 214, 26, 26, 94, 94, 26, 26, 214, 214, 10, 11, 109, 79, 109, 11, 149, 183, 149, 123, 29, 63, 29, 123, 149, 183, 149, 107, 12, 12, 12, 12, 148, 148, 148, 148, 28, 28, 28, 28, 148, 148, 148, 148, 12, 13, 47, 13, 211, 181, 151, 181, 211, 61, 31, 61, 211, 181, 151, 181, 211, 45, 14, 14, 210, 210, 150, 150, 210, 210, 30, 30, 210, 210, 150, 150, 210, 210, 14, 15, 0, 34, 0, 102, 0, 34, 0, 238, 0, 34, 0, 102, 0, 34, 0, 254,
	}
	kgmTableV2 = []byte{
		184, 213, 61, 178, 233, 175, 120, 140, 131, 51, 113, 81, 118, 160, 205, 55, 47, 62, 53, 141, 169, 190, 152, 183, 231, 140, 34, 206, 90, 97, 223, 104, 105, 137, 254, 165, 182, 222, 169, 119, 252, 200, 189, 189, 229, 109, 62, 90, 54, 239, 105, 78, 190, 225, 233, 102, 28, 243, 217, 2, 182, 242, 18, 155, 68, 208, 111, 185, 53, 137, 182, 70, 109, 115, 130, 6, 105, 193, 237, 215, 133, 194, 48, 223, 162, 98, 190, 121, 45, 98, 98, 61, 13, 126, 190, 72, 137, 35, 2, 160, 228, 213, 117, 81, 50, 2, 83, 253, 22, 58, 33, 59, 22, 15, 195, 178, 187, 179, 226, 186, 58, 61, 19, 236, 246, 1, 69, 132, 165, 112, 15, 147, 73, 12, 100, 205, 49, 213, 204, 76, 7, 1, 158, 0, 26, 35, 144, 191, 136, 30, 59, 171, 166, 62, 196, 115, 71, 16, 126, 59, 94, 188, 227, 0, 132, 255, 9, 212, 224, 137, 15, 91, 88, 112, 79, 251, 101, 216, 92, 83, 27, 211, 200, 198, 191, 239, 152, 176, 80, 79, 15, 234, 229, 131, 88, 140, 40, 44, 132, 103, 205, 208, 158, 71, 219, 39, 80, 202, 244, 99, 99, 232, 151, 127, 27, 75, 12, 194, 193, 33, 76, 204, 88, 245, 148, 82, 163, 243, 211, 224, 104, 244, 0, 35, 243, 94, 10, 123, 147, 221, 171, 18, 178, 19, 232, 132, 215, 167, 159, 15, 50, 76, 85, 29, 4, 54, 82, 220, 3, 243, 249, 78, 66, 233, 61, 97, 239, 124, 182, 179, 147, 80,
	}
)

func kgmMaskV1(o int) byte {
	var v byte
	for o >= 0x11 {
		v ^= kgmTable1[o%272]
		o >>= 4
		v ^= kgmTable2[o%272]
		o >>= 4
	}
	return v
}

func kgmDecryptByte(enc byte, filekey [17]byte, off int) byte {
	mask := kgmTableV2[off%272] ^ kgmMaskV1(off>>4)
	x := mask ^ enc ^ filekey[off%17]
	return x ^ ((x & 0x0F) << 4)
}

// ---------------- 主流程 ----------------
const (
	headerMagicSize = 0x48 // 到 audioHash 之前
)

type work struct {
	path string
	out  string
	name string
}

var (
	keyMap   map[string]string
	keyMapMu sync.RWMutex
	stats    int64 = 0
)

func lookupKey(hash string) (string, bool) {
	keyMapMu.RLock()
	defer keyMapMu.RUnlock()
	v, ok := keyMap[hash]
	return v, ok
}

func loadKeyFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.Contains(line, "$") {
			continue
		}
		i := strings.Index(line, "$")
		m[line[:i]] = line[i+1:]
	}
	return m, sc.Err()
}

func detectExt(head []byte) string {
	if len(head) >= 4 {
		if string(head[:4]) == "fLaC" {
			return "flac"
		}
		if string(head[:4]) == "OggS" {
			return "ogg"
		}
		if string(head[:4]) == "RIFF" {
			return "wav"
		}
		if string(head[:4]) == "M4A " || string(head[4:8]) == "ftyp" {
			return "m4a"
		}
		if string(head[:3]) == "ID3" || (head[0] == 0xFF && head[1]&0xE0 == 0xE0) {
			return "mp3"
		}
	}
	return ""
}

// 解密单个文件，返回输出路径
func decryptFile(inPath, outDir, baseName string) (string, string, error) {
	src, err := os.Open(inPath)
	if err != nil {
		return "", "", err
	}
	defer src.Close()

	var head [0x44]byte
	if _, err := src.ReadAt(head[:], 0); err != nil {
		return "", "", fmt.Errorf("读取头失败: %w", err)
	}
	var magic [16]byte
	copy(magic[:], head[0:16])
	if magic != kgmMagic {
		return "", "", errors.New("不是酷狗加密文件 (magic 不匹配)")
	}
	headerLen := int64(binary.LittleEndian.Uint32(head[0x10:0x14]))
	version := binary.LittleEndian.Uint32(head[0x14:0x18])

	switch version {
	case 5: // KGG -> QMC2
		var b4 [4]byte
		if _, err := src.ReadAt(b4[:], 0x44); err != nil {
			return "", "", err
		}
		hashLen := int(binary.LittleEndian.Uint32(b4[:]))
		if hashLen <= 0 || hashLen > 256 {
			return "", "", fmt.Errorf("hash 长度异常: %d", hashLen)
		}
		hash := make([]byte, hashLen)
		if _, err := src.ReadAt(hash, 0x48); err != nil {
			return "", "", err
		}
		ekey, ok := lookupKey(string(hash))
		if !ok {
			return "", "", fmt.Errorf("密钥不存在 (hash=%s)", string(hash))
		}
		dec, err := createQMC2(ekey)
		if err != nil {
			return "", "", fmt.Errorf("创建 QMC2 失败: %w", err)
		}
		return decryptStream(src, headerLen, outDir, baseName, dec)
	case 3: // KGM v3 -> XOR 掩码
		var fk [17]byte
		if _, err := src.ReadAt(fk[:16], 0x1C); err != nil {
			return "", "", err
		}
		return decryptStreamKGM(src, headerLen, fk, outDir, baseName)
	default:
		return "", "", fmt.Errorf("不支持的加密版本: %d", version)
	}
}

func decryptStream(src *os.File, headerLen int64, outDir, baseName string, dec qmc2) (string, string, error) {
	tmpOut := filepath.Join(outDir, baseName+".dec")
	dst, err := os.Create(tmpOut)
	if err != nil {
		return "", "", err
	}
	bw := bufio.NewWriterSize(dst, 1<<20)
	buf := make([]byte, 1<<20)
	var offset uint64
	var head4 []byte
	for {
		n, er := src.ReadAt(buf, headerLen+int64(offset))
		if n > 0 {
			dec.Decrypt(buf[:n], offset)
			if head4 == nil && n >= 4 {
				head4 = append([]byte(nil), buf[:4]...)
			}
			if _, ew := bw.Write(buf[:n]); ew != nil {
				dst.Close()
				os.Remove(tmpOut)
				return "", "", ew
			}
			offset += uint64(n)
		}
		if er != nil {
			break
		}
	}
	bw.Flush()
	dst.Close()
	ext := detectExt(head4)
	if ext == "" {
		os.Remove(tmpOut)
		return "", "", errors.New("解密后不是有效音频 (魔数不匹配)")
	}
	final := filepath.Join(outDir, baseName+"."+ext)
	os.Rename(tmpOut, final)
	return final, ext, nil
}

func decryptStreamKGM(src *os.File, headerLen int64, fk [17]byte, outDir, baseName string) (string, string, error) {
	tmpOut := filepath.Join(outDir, baseName+".dec")
	dst, err := os.Create(tmpOut)
	if err != nil {
		return "", "", err
	}
	bw := bufio.NewWriterSize(dst, 1<<20)
	buf := make([]byte, 1<<20)
	var offset int64
	var head4 []byte
	for {
		n, er := src.ReadAt(buf, headerLen+offset)
		if n > 0 {
			for i := 0; i < n; i++ {
				buf[i] = kgmDecryptByte(buf[i], fk, int(offset)+i)
			}
			if head4 == nil && n >= 4 {
				head4 = append([]byte(nil), buf[:4]...)
			}
			if _, ew := bw.Write(buf[:n]); ew != nil {
				dst.Close()
				os.Remove(tmpOut)
				return "", "", ew
			}
			offset += int64(n)
		}
		if er != nil {
			break
		}
	}
	bw.Flush()
	dst.Close()
	ext := detectExt(head4)
	if ext == "" {
		os.Remove(tmpOut)
		return "", "", errors.New("解密后不是有效音频")
	}
	final := filepath.Join(outDir, baseName+"."+ext)
	os.Rename(tmpOut, final)
	return final, ext, nil
}

func main() {
	var (
		inDir  = flag.String("in", "", "输入目录 (递归扫描)")
		outDir = flag.String("out", "", "输出目录")
		keyF   = flag.String("key", filepath.Join(filepath.Dir(os.Args[0]), "kgg.key"), "kgg.key 路径")
		jobs   = flag.Int("j", runtime.NumCPU(), "并发数")
	)
	flag.Parse()
	if *inDir == "" || *outDir == "" {
		fmt.Println("用法: kggdec -in <目录> -out <目录> [-key kgg.key] [-j N]")
		os.Exit(2)
	}
	m, err := loadKeyFile(*keyF)
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载 kgg.key 失败:", err)
		os.Exit(1)
	}
	keyMap = m
	fmt.Printf("已加载密钥 %d 条\n", len(m))
	if err := os.MkdirAll(*outDir, 0755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var files []string
	filepath.Walk(*inDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		files = append(files, p)
		return nil
	})
	fmt.Printf("扫描到 %d 个文件\n", len(files))

	ch := make(chan string, len(files))
	for _, f := range files {
		ch <- f
	}
	close(ch)

	var (
		wg       sync.WaitGroup
		okN      int64
		errN     int64
		errMu    sync.Mutex
		errLines []string
	)
	for i := 0; i < *jobs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range ch {
				base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
				base = strings.TrimSuffix(base, ".kgg")
				base = strings.TrimSuffix(base, ".kgm")
				base = strings.TrimSuffix(base, ".kgma")
				base = strings.TrimSuffix(base, ".vpr")
				base = strings.TrimSuffix(base, "_MQ")
				base = strings.TrimSuffix(base, "_SQ")
				base = strings.TrimSuffix(base, "_HQ")
				base = strings.TrimSuffix(base, "_ZQ")
				out, ext, err := decryptFile(p, *outDir, base)
				if err != nil {
					atomic.AddInt64(&errN, 1)
					errMu.Lock()
					errLines = append(errLines, fmt.Sprintf("失败: %s -> %v", filepath.Base(p), err))
					errMu.Unlock()
					continue
				}
				atomic.AddInt64(&okN, 1)
				_ = out
				_ = ext
			}
		}()
	}
	wg.Wait()
	fmt.Printf("解密完成: 成功 %d, 失败 %d\n", okN, errN)
	for _, l := range errLines {
		fmt.Println(l)
	}
}
