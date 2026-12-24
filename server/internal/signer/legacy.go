package signer

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

var (
	legacyProfileID     = []byte("1588093228")
	legacyMagicField1   = mustHex("f7e85ffad7d7dc3bd62ac87057cf6118")
	legacyPrefix4001    = mustHex("4001000000000000")
	legacyZiMaterial    = mustHex("8ebdfa3806ecc5cee79423e6029ed82540bc2218bb7eaef71cb691f7aa8aa2f5")
	legacyTtKey         = mustHex("f1593376766ea98d34f31b057a9d5be4")
	legacyTtIV          = mustHex("1fe109a4125283f418de9e051a969e12")
	legacyHeaderBase    = mustHex("03000000f7e85ffad7d7dc3bd62ac87057cf6118")
	legacyKiBoxes       = mustBase64("+n0Ia5xZs0sEXznQOEqRmQBnpiCf9U2Ccybu3xhmgzOAAxn72f6uqqmwUsYL83klTni0NqxdGieeiNu9PGPsSRXBMB/cuFbUbM3KCUPINaPvHvSW0vwOcnuUhNHqRVpiAj/TEoE0K91+5ijypUYTATsh9mE3KSoN7Yyvv51cuyR2D3XkU4nhmI2xmmVwT1RMWKtub4sjxAcRDLrPoKSO2AU9FLLadMPX577Wf95IFj6FkKFVt3dCIsmGUC4X+WQxLJvxbRxEaOPpqJOXyzJX6+Vxaq3AzMfF/WAdoi1Hp+JRaV56zgpBtpWP97mH4DoGEIq1+FvV8LyS/3wvwugbQOwb2r26mJEMsiuDQTRn+wrYdrVGBVlhI3WQhyrjUBVMrLF5667llUcEaPCGPVGLD8qO5LlO8hKCvA7V9+8oJc9bXelqVQLhM76T5/WtnT45JKji+hdX0HoNCDDWuKON/QeaxB5uImSX0h2wv0VmP2zd2yeApxHcpsVS+MC2yFwAc2B7oBkTqsk1SEvTpM2fmfMQREBUfin0Bh+iq6EvPPavhWI2IX9e3yAas7Tm/3KEj2UmlFp36kN4x0rMLBRrxuh0U/zUHM4xcAMYjJY4MonxOl/X+alpt2M3WMI7w3HLnpIBigtNiJu7T21v4P6lSd5WFgntnMEt7oF92XzRLkJbTcGmXepE/UVOG6E/0YnhfS+q26utWcuxzpooyeD2cDlK1/8w9d28VzsRjbLuALbmGlp8+d7EzS6Au7lMpZ+ECMZvQmzwJ+eLOpxR+2chdUExp8ogQyq3v9l68rX4jCwjg0+PYKAEEzcU4wHFY2ZcdIHfWL1okD3SszT0GZMyKdZJrg1L2AeerB4tC0C4crp2EHGo5FYdSP7lwkeR2ocmnR+Ia8CYviUJlzOjhRZef9xuVOn3qcjow3fQgivsAmKKkg4+sA8F8/GWeDiGNhg8JM8KtFPMYWWkx5TVFX5t73kiNRJqjlIGVXtGZFCV4gzt0xcDopuZ6xz8r9Rzafpf9ywev8jh8592gHFIqpStZPuJxmDDMrNN0uBE3V+oscdoIzTJbRJ/t+sVvqnReJOgDJKk10fjisJwqyZBmnmn2BSFj8BvVtCMEbkuPOKdzw7eA11GPs04Qw8zWtkaZWwiO/wwpojqN6K0jY5RnNZA7vn4hPSul+nKCkVnVwQvg1zVxcSCtqORmB9KrJaBbssbCQivGJVJfVTt+hYxOtq4ZvWl8f4QAQZ0zGPffCgl9s6yT4vlvIdpu4YhBwA25wtQWZsc6GJYGWHyvSdeuh3mmUI9DSq13Fsp8C1MU3tqc04/df9LoTUXVXI5INOw/e8C7Hd+5CvbkMEFnnrUUmskEw==")
	legacyPiBytes       = mustHex("0f0704000908030a060b050d0e010c020f05080c0009020103070e060b0a0d04060500070c000a04080f010b0d09020e060b02050403080101070a000d0c090e0d070e0f0b0208030c0509010004060a0d0902060f0b0a040807000c0503010e0c090f07060f030e020d0405010b0a000c050a090e0802040407030f01060b000b0f0408020a0700090d06010e03050c0b060a0508020c03070f0e090d0001040906080f050800040a0b030d01020c0e090d0c0604070a03030f00080105020e01000d0f090a0b0e0402080703060c0501080a0c0f0905060b000304020e070d04080f000c0f0e0d0a01060207090503040205080d0b0a0606000e0f070c09030a08040f000b01060d0c0709030e05020a070b050f00020e0108030d0c0609040d070f08050f06040b0a0e0c090002030d0c020704010b0e0e08060f09050003")
	legacyMd5ZiSeeds    = [5]uint32{2306929307, 3948190847, 2961647323, 3557602790, 3908393444}
	legacyShaSeeds      = [6]uint32{3299313024, 3015769401, 3314308742, 3383376807, 4121406962, 2520526545}
	legacyShaConfigs    = [6][11]int{
		{101, 5, 7, 6, 3, 2, 1, 0, 5, 4, 3},
		{96, 0, 6, 7, 5, 3, 2, 1, 5, 4, 4},
		{96, 7, 6, 2, 1, 4, 0, 5, 4, 3, 5},
		{99, 3, 6, 2, 4, 5, 1, 0, 0, 7, 6},
		{96, 0, 5, 6, 7, 3, 1, 2, 5, 4, 4},
		{100, 2, 0, 3, 5, 4, 6, 7, 2, 1, 5},
	}

	legacySessionOnce sync.Once
	legacySessionPN   string
	legacySessionCT   int64
)

func initLegacySession() (string, int64) {
	legacySessionOnce.Do(func() {
		var b [18]byte
		_, _ = io.ReadFull(rand.Reader, b[:])
		legacySessionPN = base64.RawURLEncoding.EncodeToString(b[:])
		legacySessionCT = time.Now().UnixMilli()
	})
	return legacySessionPN, legacySessionCT
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func mustBase64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func legacyNt(data []byte) uint32 {
	return (rawChecksum(data, 539100192, 12) | 4) ^ 16777216
}

func legacyZi(selector uint32, qBytes, bodyBytes, epochLE []byte, epoch uint32) []byte {
	o := (selector & 13) * 86
	a := ((o >> 15) & 255) + ((o >> 8) & 255)
	c := legacyMd5ZiSeeds[a]
	s := (c + epoch + 1) & 255
	u := c + epoch
	f := (u + 5) & 7

	h := [8]uint32{132, 150, 119, 157, 212, 21, 11, 248}
	var x [64]byte
	copy(x[0:32], qBytes)
	copy(x[32:48], bodyBytes)
	copy(x[48:52], epochLE)
	for idx, hv := range h {
		x[52+idx] = byte(((hv | (hv << 8)) >> f) & 255)
	}
	x[60], x[61], x[62], x[63] = 0xa0, 0x01, 0x00, 0x00

	var perm [64]int
	base := int(a) << 6
	for i := 0; i < 64; i++ {
		perm[i] = int(legacyPiBytes[base+i])
	}
	head := publicMd5Mi(x[:], u, perm, s)
	out := make([]byte, 20)
	copy(out[0:16], head)
	binary.LittleEndian.PutUint32(out[16:20], legacyNt(head))
	return out
}

// legacyJi implements ji(r, e, t, n) from THLRedGuo hongguo.js (v04.06.04 legacy signer).
func legacyJi(qBytes, bodyBytes, epochLE []byte, epoch uint32) []byte {
	i := ce(ce(ce(539167016, qBytes), bodyBytes), epochLE)
	o := i & 15
	a := (o * 171) >> 9
	c := o - a*3
	if c == 2 {
		return legacyZi(i, qBytes, bodyBytes, epochLE, epoch)
	}
	if c != 0 {
		combined := make([]byte, 0, len(qBytes)+len(bodyBytes))
		combined = append(combined, qBytes...)
		combined = append(combined, bodyBytes...)
		out := make([]byte, 0, 16+len(bodyBytes)+4)
		out = append(out, qBytes[:16]...)
		out = append(out, bodyBytes...)
		out = append(out, le32Bytes(legacyNt(combined))...)
		return out
	}

	u := legacyShaSeeds[a]
	f := (u + epoch + 1) & 255
	h := u + epoch

	var x [64]uint32
	for k := 0; k < 64; k++ {
		x[k] = rotr32(publicShaK[k], uint(f))
	}

	y := (h + 2) & 7
	iArr := [4]uint32{250, 69, 97, 215}

	var l [64]byte
	copy(l[0:32], qBytes)
	copy(l[32:48], bodyBytes)
	copy(l[48:52], epochLE)
	for idx, iv := range iArr {
		l[52+idx] = byte(((iv | (iv << 8)) >> y) & 255)
	}
	l[62] = 0x01
	l[63] = 0xa0

	var p [128]uint32
	for k := 0; k < 16; k++ {
		p[k] = binary.BigEndian.Uint32(l[k*4 : k*4+4])
	}
	g := p[0]
	for k := 0; k < 112; k++ {
		T := p[k+1]
		b := p[k+14]
		A := rotl32(T, 14) ^ rotl32(T, 25) ^ (T >> 3)
		D := rotl32(b, 13) ^ rotl32(b, 15) ^ (b >> 10)
		p[16+k] = g + p[k+9] + A + D
		g = T
	}

	var v [8]uint32
	for k := 0; k < 8; k++ {
		v[k] = rotr32(publicShaInitV[k], uint(h&31))
	}

	cfg := legacyShaConfigs[a]
	R := v
	for k := 0; k < cfg[0]; k++ {
		T := u + uint32(k)
		b := p[T&127]
		A := ((R[cfg[3]] ^ R[cfg[4]]) & R[cfg[1]]) ^ R[cfg[3]]
		D := rotl32(R[cfg[1]], 26) ^ rotl32(R[cfg[1]], 21) ^ rotl32(R[cfg[1]], 7)
		w := b + A + D + x[T&63] + R[cfg[5]]
		H := rotl32(R[cfg[2]], 30) ^ rotl32(R[cfg[2]], 19) ^ rotl32(R[cfg[2]], 10)
		O := (R[cfg[2]] & R[cfg[6]]) | ((R[cfg[2]] | R[cfg[6]]) & R[cfg[7]])
		P := H + O
		q := R[cfg[9]]

		last := R[7]
		copy(R[1:], R[:7])
		R[0] = last

		R[cfg[10]] = P + w
		R[cfg[8]] = q + w
	}

	var L [32]byte
	for k := 0; k < 8; k++ {
		binary.BigEndian.PutUint32(L[k*4:k*4+4], R[k]+v[k])
	}
	head := make([]byte, 16)
	for k := 0; k < 16; k++ {
		head[k] = L[k] ^ L[16+k]
	}
	out := make([]byte, 20)
	copy(out[0:16], head)
	binary.LittleEndian.PutUint32(out[16:20], legacyNt(head))
	return out
}

// legacyGorgon implements Wi(query, body, epoch, rand16).
func legacyGorgon(query string, body []byte, epoch uint32, rand16 uint16) string {
	var o [20]byte
	qSum := md5.Sum([]byte(query))
	copy(o[0:4], qSum[0:4])
	if len(body) > 0 {
		bSum := md5.Sum(body)
		copy(o[4:8], bSum[0:4])
	}
	binary.LittleEndian.PutUint32(o[12:16], 67503104)
	binary.BigEndian.PutUint32(o[16:20], epoch)

	a := [8]byte{74, 64, 22, byte(rand16 >> 8), 71, 108, 1, byte(rand16)}
	c := weirdRC4(o[:], a[:])

	for s := 0; s < len(c); s++ {
		u := (c[s] >> 4) | (c[s] << 4)
		var f byte
		if s+1 < len(c) {
			f = c[s+1]
		} else {
			f = c[0]
		}
		c[s] = ^(viBitRev(f^u) ^ 20)
	}

	out := make([]byte, 6+len(c))
	out[0], out[1] = 0x84, 0x04
	out[2], out[3], out[4], out[5] = byte(rand16), byte(rand16>>8), 64, 1
	copy(out[6:], c)
	return hex.EncodeToString(out)
}

// legacyHelios implements eo(epoch) using legacy public ID 1588093228.
func legacyHelios(epoch, rand32 uint32) string {
	return publicProfileHelios(epoch, legacyProfileID, rand32)
}

type legacyTtCipher struct {
	box   [256]byte
	con2  [4]int
	order [16]int
	keys  [12][4]byte
}

func newLegacyTtCipher(key []byte, epoch uint32) *legacyTtCipher {
	ws := epoch & 3
	con2Table := [4][4]int{
		{1, 0, 2, 3},
		{2, 0, 3, 1},
		{0, 1, 3, 2},
		{1, 0, 2, 3},
	}
	orderTable := [4][16]int{
		{0, 9, 14, 11, 4, 13, 2, 7, 8, 1, 6, 15, 12, 5, 10, 3},
		{0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11},
		{0, 9, 14, 7, 4, 13, 2, 11, 8, 1, 6, 3, 12, 5, 10, 15},
		{0, 9, 14, 11, 4, 13, 2, 7, 8, 1, 6, 15, 12, 5, 10, 3},
	}
	nTable := [4]uint32{3389152732, 2185086278, 3376547203, 3264750175}

	c := &legacyTtCipher{
		con2:  con2Table[ws],
		order: orderTable[ws],
	}
	copy(c.box[:], legacyKiBoxes[ws*256:(ws+1)*256])

	scalar := nTable[ws]
	var a [48]byte
	for i := 0; i < 16; i++ {
		a[i] = byte(scalar>>uint((i%4)*8)) ^ key[i%len(key)]
	}
	cnt := uint(8)
	for s := 4; s < 12; s++ {
		u := 4 * (s - 1)
		f, h, d, x := a[u], a[u+1], a[u+2], a[u+3]
		if (s & 3) == 0 {
			y := byte(scalar>>(cnt&24)) ^ c.box[h]
			h = c.box[d]
			d = c.box[x]
			x = c.box[f]
			f = y
		}
		cnt += 2
		a[u+4] = f ^ a[u-12]
		a[u+5] = h ^ a[u-11]
		a[u+6] = d ^ a[u-10]
		a[u+7] = x ^ a[u-9]
	}
	for s := 0; s < 12; s++ {
		copy(c.keys[s][:], a[s*4:s*4+4])
	}
	return c
}

func (c *legacyTtCipher) block(in []byte) [16]byte {
	var st [4][4]byte
	for r := 0; r < 4; r++ {
		copy(st[r][:], in[r*4:r*4+4])
	}
	addCon := func(start int) {
		for r := 0; r < 4; r++ {
			for col := 0; col < 4; col++ {
				st[r][col] ^= c.keys[start+r][c.con2[col]]
			}
		}
	}
	add := func(start int) {
		for r := 0; r < 4; r++ {
			for col := 0; col < 4; col++ {
				st[r][col] ^= c.keys[start+r][col]
			}
		}
	}

	addCon(0)
	for round := 1; round < 3; round++ {
		// sub: S-box then permute rows by con2
		var tmp [4][4]byte
		for r := 0; r < 4; r++ {
			for col := 0; col < 4; col++ {
				tmp[r][col] = c.box[st[r][col]]
			}
		}
		for r := 0; r < 4; r++ {
			st[r] = tmp[c.con2[r]]
		}

		// shift: flatten and reorder by order
		var flat [16]byte
		for r := 0; r < 4; r++ {
			copy(flat[r*4:r*4+4], st[r][:])
		}
		for n := 0; n < 16; n++ {
			st[n/4][n%4] = flat[c.order[n]]
		}

		if round == 1 {
			// shiftCon: permute columns by con2
			var colTmp [4][4]byte
			for r := 0; r < 4; r++ {
				for col := 0; col < 4; col++ {
					colTmp[r][col] = st[r][c.con2[col]]
				}
			}
			st = colTmp

			// MixColumns (Yi)
			for col := 0; col < 4; col++ {
				tot := st[0][col] ^ st[1][col] ^ st[2][col] ^ st[3][col]
				first := st[0][col]
				st[0][col] ^= tot ^ xtime(st[0][col]^st[1][col])
				st[1][col] ^= tot ^ xtime(st[1][col]^st[2][col])
				st[2][col] ^= tot ^ xtime(st[2][col]^st[3][col])
				st[3][col] ^= tot ^ xtime(st[3][col]^first)
			}
		}
		addCon(round * 4)
	}
	add(4)

	var out [16]byte
	for r := 0; r < 4; r++ {
		copy(out[r*4:r*4+4], st[r][:])
	}
	return out
}

func (c *legacyTtCipher) encrypt(data, iv []byte) []byte {
	var extracted [32]byte
	for u := 0; u < 31; u++ {
		f := u * 8
		l := ((data[f] >> 4) & 2) |
			(data[f+1] & 64) |
			((data[f+2] >> 2) & 1) |
			((data[f+3] << 3) & 128) |
			((data[f+4] >> 1) & 4) |
			((data[f+5] << 3) & 16) |
			((data[f+6] << 5) & 32) |
			((data[f+7] >> 4) & 8)
		extracted[u] = l
	}
	extracted[31] = 1

	var prev [16]byte
	copy(prev[:], iv[:16])
	var coded [32]byte
	for off := 0; off < 32; off += 16 {
		var blk [16]byte
		for j := 0; j < 16; j++ {
			blk[j] = extracted[off+j] ^ prev[j]
		}
		prev = c.block(blk[:])
		copy(coded[off:off+16], prev[:])
	}

	s := append([]byte(nil), data...)
	for u := 0; u < 31; u++ {
		f := u * 8
		h := coded[u]
		s[f] = (s[f] & 223) | ((h << 4) & 32)
		s[f+1] = (s[f+1] & 191) | (h & 64)
		s[f+2] = (s[f+2] & 251) | ((h << 2) & 4)
		s[f+3] = (s[f+3] & 239) | ((h >> 3) & 16)
		s[f+4] = (s[f+4] & 247) | ((h + h) & 8)
		s[f+5] = (s[f+5] & 253) | ((h >> 3) & 2)
		s[f+6] = (s[f+6] & 254) | ((h >> 5) & 1)
		s[f+7] = (s[f+7] & 127) | ((h << 4) & 128)
	}

	out := make([]byte, 1+len(s))
	out[0] = coded[31]
	copy(out[1:], s)
	return out
}

func appendProfileFloat(dst []byte, field uint64, val float32) []byte {
	dst = append(dst, encodeWordVarint(field*8+5)...)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(val))
	return append(dst, b[:]...)
}

func appendProfileString(dst []byte, field uint64, val string) []byte {
	if val == "" {
		return dst
	}
	return appendProfileBytes(dst, field, []byte(val))
}

func legacyDeviceProto(deviceID, pn string, ct int64) []byte {
	out := make([]byte, 0, 256)
	out = appendProfileInteger(out, 1, 1)
	out = appendProfileInteger(out, 2, 2)
	out = appendProfileString(out, 3, "8662")
	out = appendProfileString(out, 4, deviceID)
	out = appendProfileString(out, 5, pn)
	out = appendProfileString(out, 6, "!noperm!")
	out = appendProfileInteger(out, 7, -888888)
	out = appendProfileInteger(out, 8, -888888)
	out = appendProfileInteger(out, 9, 3)
	out = appendProfileInteger(out, 10, -888888)
	out = appendProfileString(out, 11, "!notset!")
	out = appendProfileString(out, 12, "Asia/Shanghai,8")
	out = appendProfileString(out, 13, "zh_CN")
	out = appendProfileInteger(out, 14, 4)
	out = appendProfileFloat(out, 16, 0)
	out = appendProfileFloat(out, 17, 0)
	out = appendProfileFloat(out, 18, 0)
	out = appendProfileFloat(out, 19, 0)
	out = appendProfileFloat(out, 20, 0)
	out = appendProfileFloat(out, 21, 0)
	out = appendProfileString(out, 22, "16")
	out = appendProfileInteger(out, 23, 41)
	out = appendProfileInteger(out, 24, 36)
	out = appendProfileInteger(out, 25, ct)
	out = appendProfileInteger(out, 26, ct)
	out = appendProfileInteger(out, 27, ct)
	out = appendProfileInteger(out, 28, ct)
	out = appendProfileInteger(out, 29, -1)
	out = appendProfileString(out, 30, "25053RT47C")
	out = appendProfileString(out, 31, "Redmi")
	out = appendProfileString(out, 32, "25053RT47C")
	out = appendProfileString(out, 33, "25053RT47C")
	out = appendProfileString(out, 34, "Xiaomi")
	out = appendProfileString(out, 35, "Redmi")
	out = appendProfileString(out, 36, "Redmi")
	out = appendProfileInteger(out, 38, 31)
	return out
}

type legacyMedusaParams struct {
	U        uint32
	F        int64 // 100..120
	H        int64 // 10001..12000
	I        uint32
	V        uint32
	NowEpoch int64
	PN       string
	CT       int64
}

func legacyMedusaWithParams(rawURL string, body []byte, epoch uint32, deviceID, versionName string, p legacyMedusaParams) string {
	var bodyHash [16]byte
	if body != nil {
		bodyHash = md5.Sum(body)
	}
	query := rawURL
	if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
		query = rawURL[idx+1:]
	}
	qHash := sm3Sum([]byte(query))
	epochLE := le32Bytes(epoch)
	c := legacyJi(qHash[:], bodyHash[:], epochLE, epoch)

	s := make([]byte, 0, 32)
	s = appendProfileInteger(s, 1, 111)
	s = appendProfileInteger(s, 2, 10)
	s = appendProfileInteger(s, 3, 694367)
	s = appendProfileInteger(s, 5, 586952199)

	d13 := make([]byte, 0, 24)
	d13 = appendProfileInteger(d13, 1, p.NowEpoch)
	d13 = appendProfileInteger(d13, 2, -2)
	d13 = appendProfileInteger(d13, 4, 200)

	d := make([]byte, 0, 320)
	d = appendProfileInteger(d, 1, p.F)
	d = appendProfileInteger(d, 2, 146331399)
	d = appendProfileInteger(d, 3, 146331396)
	d = appendProfileInteger(d, 5, 7)
	d = appendProfileString(d, 6, "v04.06.04.03-bugfix")
	d = appendProfileInteger(d, 7, p.H)
	d = appendProfileBytes(d, 12, legacyDeviceProto(deviceID, p.PN, p.CT))
	d = appendProfileBytes(d, 13, d13)
	d = appendProfileString(d, 14, versionName)

	xIn := make([]byte, 0, len(query)+len(bodyHash)+4)
	xIn = append(xIn, query...)
	xIn = append(xIn, bodyHash[:]...)
	xIn = append(xIn, "none"...)
	x := sm3Sum(xIn)

	y := make([]byte, 0, 640)
	y = appendProfileBytes(y, 1, legacyMagicField1)
	y = appendProfileInteger(y, 2, 3)
	y = appendProfileInteger(y, 3, int64(p.U))
	y = appendProfileString(y, 4, "8662")
	y = appendProfileString(y, 5, deviceID)
	y = appendProfileString(y, 6, "1588093228")
	y = appendProfileString(y, 7, versionName)
	y = appendProfileString(y, 8, "v04.06.04-ml-android")
	y = appendProfileInteger(y, 9, 67503104)
	y = appendProfileBytes(y, 10, legacyPrefix4001)
	y = appendProfileInteger(y, 12, int64(epoch))
	y = appendProfileBytes(y, 13, c)
	y = appendProfileBytes(y, 14, qHash[:6])
	y = appendProfileBytes(y, 15, s)
	y = appendProfileString(y, 16, p.PN)
	y = appendProfileInteger(y, 17, int64(epoch))
	y = appendProfileBytes(y, 19, x[:])
	y = appendProfileString(y, 20, "none")
	y = appendProfileInteger(y, 21, 312)
	y = appendProfileBytes(y, 23, d)
	y = appendProfileString(y, 24, `{"cmr":16777216,"cmr2":16777216,"un_h":1879194040,"vpn":0,"kd":0,"fkd":3672518972,"pd":-1872573247,"dyn":"","do":0,"tk":true}`)

	seed, streamKey := deriveZi(legacyZiMaterial, p.I)
	xi := computeXi(y, seed)
	payload := make([]byte, len(legacyPrefix4001)+len(xi))
	copy(payload, legacyPrefix4001)
	copy(payload[len(legacyPrefix4001):], xi)
	for lIdx, rIdx := 0, len(payload)-1; lIdx < rIdx; lIdx, rIdx = lIdx+1, rIdx-1 {
		payload[lIdx], payload[rIdx] = payload[rIdx], payload[lIdx]
	}
	for k := range payload {
		payload[k] ^= streamKey[byte(^k)&3]
	}

	g := ((uint32(qHash[0]) & 63) << 14) | 402653185 | ((uint32(c[0]) & 63) << 8)
	uBuf := make([]byte, 0, 1+4+4+len(payload)+2)
	uBuf = append(uBuf, 53)
	uBuf = append(uBuf, le32Bytes(p.V)...)
	uBuf = append(uBuf, le32Bytes(g)...)
	uBuf = append(uBuf, payload...)
	uBuf = append(uBuf, byte(p.I>>16), byte(p.I>>24))

	rEnc := newLegacyTtCipher(legacyTtKey, epoch).encrypt(uBuf, legacyTtIV)

	var header [20]byte
	for k := 0; k < 20; k += 4 {
		val := binary.LittleEndian.Uint32(legacyHeaderBase[k : k+4])
		binary.LittleEndian.PutUint32(header[k:k+4], val^epoch)
	}

	out := make([]byte, 0, 20+4+len(rEnc))
	out = append(out, header[:]...)
	out = append(out, byte(p.I), byte(p.I>>8), 0, 1)
	out = append(out, rEnc...)
	return base64.StdEncoding.EncodeToString(out)
}

// LegacySign produces legacy v04.06.04 signature headers (Wi, eo, Qi) used as fallback
// when upstream endpoints reject v04.10.03 x-medusa with an empty response body.
func LegacySign(rawURL string, body []byte, epoch uint32, dev Device, versionName string) (SignHeaders, error) {
	if versionName == "" {
		versionName = AppVersionName
	}
	rng := CryptoRand{}
	gorgonRand, err := rng.Uint16()
	if err != nil {
		return SignHeaders{}, err
	}
	heliosRand, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}
	uVal, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}
	fRand, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}
	hRand, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}
	iVal, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}
	vVal, err := rng.Uint32Big()
	if err != nil {
		return SignHeaders{}, err
	}

	query := rawURL
	if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
		query = rawURL[idx+1:]
	}
	pn, ct := initLegacySession()
	medusa := legacyMedusaWithParams(rawURL, body, epoch, dev.DeviceID, versionName, legacyMedusaParams{
		U:        uVal,
		F:        int64(fRand%21) + 100,
		H:        int64(hRand%2000) + 10001,
		I:        iVal,
		V:        vVal,
		NowEpoch: int64(epoch),
		PN:       pn,
		CT:       ct,
	})

	return SignHeaders{
		XGorgon:  legacyGorgon(query, body, epoch, gorgonRand),
		XKhronos: formatInt64(int64(epoch)),
		XLadon:   base64.StdEncoding.EncodeToString(be32Bytes(epoch)),
		XArgus:   base64.StdEncoding.EncodeToString(le32Bytes(epoch)),
		XHelios:  legacyHelios(epoch, heliosRand),
		XMedusa:  medusa,
	}, nil
}
