package signer

import (
	"crypto/sha512"
	"encoding/binary"
	"net/url"
)

// REF L277182: medusa device block derived deterministically from the device_id hash.
type medusaDeviceBlock struct {
	appVer string
	bytes  []byte
}

func pickU32(hash []byte, index int, mod uint32) uint32 {
	return binary.LittleEndian.Uint32(hash[index*4:]) % mod
}

func appendProfileEmpty(dst []byte, field uint64) []byte {
	dst = append(dst, encodeWordVarint(field*8+2)...)
	return append(dst, 0)
}

var medusaStorageSeeds = [5]float64{106.83, 108.57, 229.36, 233.91, 487.62}
var medusaMemorySeeds = [4]float64{5.37, 7.42, 11.18, 15.07}

// buildMedusaDeviceBlock implements REF L277182: derive a stable device environment
// block from sha256("medusa-device\0"+deviceId) seeded from query-declared device facts.
func buildMedusaDeviceBlock(deviceID string, launchMillis int64, query string, nowMillis int64) *medusaDeviceBlock {
	vals, err := url.ParseQuery(query)
	if err != nil {
		return nil
	}
	model := vals.Get("device_type")
	if model == "" {
		return nil
	}
	appVer := vals.Get("version_name")
	if appVer == "" {
		appVer = "!notset!"
	}
	brand := vals.Get("device_brand")
	if brand == "" {
		brand = "!notset!"
	}
	osVer := vals.Get("os_version")
	if osVer == "" {
		osVer = "!notset!"
	}

	// REF L277182 + REF L67508: the reference runtime routes createHash('sha256') to
	// SHA-512 (only "md5" is special-cased), so the device block hash is sha512.
	h := sha512.Sum512([]byte("medusa-device\x00" + deviceID))
	storage := medusaStorageSeeds[pickU32(h[:], 0, 5)] + float64(pickU32(h[:], 1, 400))/1000
	memory := medusaMemorySeeds[pickU32(h[:], 2, 4)] + float64(pickU32(h[:], 3, 90))/1000
	const day = int64(86400000)
	installMs := int64(1795440816000) - day - int64(pickU32(h[:], 4, uint32(20*day)))
	storageFree := storage * (0.25 + float64(pickU32(h[:], 5, 500))/1000)
	memFree := 0.35 + float64(pickU32(h[:], 6, 900))/1000

	notSet := []byte("!notset!")
	noPerm := []byte("!noperm!")
	const noPermInt = int64(-888888)

	var b []byte
	b = appendProfileInteger(b, 1, 1)
	b = appendProfileBytes(b, 3, []byte("8662"))
	b = appendProfileBytes(b, 4, []byte(deviceID))
	b = appendProfileBytes(b, 5, notSet)
	b = appendProfileBytes(b, 6, noPerm)
	b = appendProfileInteger(b, 7, noPermInt)
	b = appendProfileInteger(b, 8, noPermInt)
	b = appendProfileInteger(b, 9, 2)
	b = appendProfileInteger(b, 10, noPermInt)
	b = appendProfileBytes(b, 11, notSet)
	b = appendProfileBytes(b, 12, []byte("Asia/Shanghai,8"))
	b = appendProfileBytes(b, 13, []byte("zh_CN"))
	b = appendProfileInteger(b, 14, 8)
	b = appendProfileFloat(b, 16, float32(storage))
	b = appendProfileFloat(b, 17, float32(storageFree))
	b = appendProfileFloat(b, 18, float32(memory))
	b = appendProfileFloat(b, 19, float32(memFree))
	b = appendProfileFloat(b, 20, float32(storage*2))
	b = appendProfileFloat(b, 21, float32(storageFree*2))
	b = appendProfileBytes(b, 22, []byte(osVer))
	b = appendProfileInteger(b, 23, 60)
	b = appendProfileInteger(b, 24, 10)
	b = appendProfileInteger(b, 25, installMs)
	b = appendProfileInteger(b, 26, launchMillis+540)
	b = appendProfileInteger(b, 27, installMs)
	b = appendProfileInteger(b, 28, nowMillis)
	b = appendProfileInteger(b, 29, 1)
	b = appendProfileBytes(b, 30, []byte(model))
	b = appendProfileBytes(b, 31, []byte(brand))
	b = appendProfileBytes(b, 32, notSet)
	b = appendProfileBytes(b, 33, notSet)
	b = appendProfileBytes(b, 34, notSet)
	b = appendProfileBytes(b, 35, []byte(brand))
	b = appendProfileBytes(b, 36, notSet)
	b = appendProfileInteger(b, 38, 3)
	b = appendProfileInteger(b, 40, launchMillis)

	return &medusaDeviceBlock{appVer: appVer, bytes: b}
}

// REF L284700: static env24 payload serialized by the reference implementation.
const medusaEnv24JSON = `{"cmr":16777216,"cmr2":16777216,"un_h":2398682137,"vpn":0,"sts":27,"kd":0,"fkd":1963693275,"pd":1442983616,"lp":"2|520830913092|521433182354|2078052786776|1081701896","fl":"0|0|2523408538|2586339478|997724116|0|0|0|0|606600138","dyn":"","do":0,"tk":true}`

// buildMedusaEnv23 implements REF L281832: per-request process environment block.
func buildMedusaEnv23(epoch uint32, launchAnchorMs int64, procPid, procPpid int64, devBlock *medusaDeviceBlock) []byte {
	uptime := int64(epoch) - launchAnchorMs/1000
	if uptime < 1 {
		uptime = 1
	}
	var e []byte
	e = appendProfileInteger(e, 1, uptime)
	e = appendProfileBytes(e, 6, []byte("v04.10.03.04-bugfix"))
	e = appendProfileInteger(e, 7, procPid)
	e = appendProfileBytes(e, 8, []byte("xiaomi_8662_64"))
	e = appendProfileBytes(e, 12, devBlock.bytes)
	e = appendProfileEmpty(e, 13)
	e = appendProfileBytes(e, 14, []byte(devBlock.appVer))
	e = appendProfileInteger(e, 15, procPpid)
	e = appendProfileInteger(e, 18, int64(epoch)+766353820)
	e = appendProfileInteger(e, 19, int64(epoch)+16)
	e = appendProfileInteger(e, 20, int64(epoch)-1072050540)
	return e
}
