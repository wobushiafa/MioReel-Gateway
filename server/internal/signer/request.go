package signer

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"strconv"
	"strings"
	"time"
)

const (
	AppVersionCode = "74932"
	AppVersionName = "7.4.9.32"
	// AppUserAgent is the upstream Android client User-Agent for 7.4.9.32.
	AppUserAgent = "com.phoenix.read/74932 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3; Cronet/TTNetVersion:04657795 2026-01-23 QuicVersion:c67e9834 2025-09-08)"

	// REF L304275: playback v5 route masquerades as 7.4.3.32 with its own TTNet build stamps.
	PlaybackV5VersionCode = "74332"
	PlaybackV5VersionName = "7.4.3.32"
	PlaybackV5UserAgent   = "com.phoenix.read/74332 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3; Cronet/TTNetVersion:8d40f833 2026-03-03 QuicVersion:21ac1950 2025-11-18)"
)

// SignedRequest holds the fully constructed URL, headers, and optional body for an upstream call.
type SignedRequest struct {
	URL     string
	Headers map[string]string
	Body    []byte
}

// CheckSelectorMod3 implements to(url, body, epoch) from REF L814.
// Returns selector % 3 (0, 1, or 2).
func CheckSelectorMod3(rawURL string, body []byte, epoch uint32) int {
	var bodyHash [16]byte
	if len(body) > 0 {
		bodyHash = md5.Sum(body)
	}
	q := rawURL
	if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
		q = rawURL[idx+1:]
	}
	qHash := sm3Sum([]byte(q))
	sel := computeSelector(qHash[:], bodyHash[:], epoch)
	return sel % 3
}

// BuildSignedRequest implements Ht(body, endpoint, extraParams, device) from REF L1008.
func BuildSignedRequest(prof *Profile, body []byte, endpoint string, extraParams []QueryKV, dev Device, now time.Time) (SignedRequest, error) {
	if prof == nil {
		return SignedRequest{}, ErrMissingConfiguration
	}
	if now.IsZero() {
		now = time.Now()
	}
	var bodyCopy []byte
	if body != nil {
		bodyCopy = body
	}
	fullURL, rticket, epoch := buildSignedURL(endpoint, bodyCopy, extraParams, dev, now)

	sigHeaders, err := prof.Sign(SignInput{
		URL:    fullURL,
		Body:   bodyCopy,
		Epoch:  epoch,
		Device: dev,
	})
	if err != nil {
		return SignedRequest{}, err
	}

	return assembleSignedRequest(fullURL, bodyCopy, rticket, sigHeaders), nil
}

// BuildV5SignedRequest implements Ht(body, endpoint, {}, device, {gzip:true, orderedPairs}) from REF L287763
// for the playback v5 route: the digest body is the gzip bytes actually sent, the URL query is
// the ordered pair list (no ts), and the _rticket value is rewritten per selector retry.
func BuildV5SignedRequest(prof *Profile, jsonBody []byte, endpoint string, orderedPairs []QueryKV, dev Device, now time.Time) (SignedRequest, error) {
	if prof == nil {
		return SignedRequest{}, ErrMissingConfiguration
	}
	if now.IsZero() {
		now = time.Now()
	}
	bodyCopy := GzipStoredDeflate(jsonBody)
	epoch := uint32(now.Unix())
	baseMs := now.UnixMilli()

	var rticket int64
	var fullURL string
	for x := int64(0); x < 32; x++ {
		rticket = baseMs + x
		pairs := make([]QueryKV, len(orderedPairs))
		copy(pairs, orderedPairs)
		for i := range pairs {
			if pairs[i].Key == "_rticket" {
				pairs[i].Value = strconv.FormatInt(rticket, 10)
			}
		}
		fullURL = endpoint + "?" + EncodeQuery(pairs)
		if CheckSelectorMod3(fullURL, bodyCopy, epoch) != 1 {
			break
		}
	}

	sigHeaders, err := prof.Sign(SignInput{
		URL:    fullURL,
		Body:   bodyCopy,
		Epoch:  epoch,
		Device: dev,
	})
	if err != nil {
		return SignedRequest{}, err
	}

	req := assembleSignedRequestWith(fullURL, bodyCopy, rticket, sigHeaders, PlaybackV5UserAgent, "application/json; charset=utf-8")
	req.Headers["Content-Encoding"] = "gzip"
	return req, nil
}

// GzipStoredDeflate reproduces gzipJsonBytes (REF L286968): a valid gzip stream built from
// stored (uncompressed) deflate blocks, so sent bytes stay byte-identical to the digested bytes.
func GzipStoredDeflate(src []byte) []byte {
	out := make([]byte, 0, len(src)+len(src)/65535*5+23)
	out = append(out, 0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03)
	off := 0
	for off < len(src) || off == 0 {
		n := len(src) - off
		if n > 65535 {
			n = 65535
		}
		fin := byte(0)
		if off+n >= len(src) {
			fin = 1
		}
		nlen := ^uint16(n)
		out = append(out, fin, byte(n), byte(n>>8), byte(nlen), byte(nlen>>8))
		out = append(out, src[off:off+n]...)
		off += n
		if len(src) == 0 {
			break
		}
	}
	crc := crc32.ChecksumIEEE(src)
	out = binary.LittleEndian.AppendUint32(out, crc)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(src)))
	return out
}

// BuildLegacySignedRequest constructs a signed request using the legacy v04.06.04 signer (Wi/eo/Qi).
func BuildLegacySignedRequest(body []byte, endpoint string, extraParams []QueryKV, dev Device, now time.Time) (SignedRequest, error) {
	if now.IsZero() {
		now = time.Now()
	}
	var bodyCopy []byte
	if body != nil {
		bodyCopy = body
	}

	fullURL, rticket, epoch := buildSignedURL(endpoint, bodyCopy, extraParams, dev, now)

	sigHeaders, err := LegacySign(fullURL, bodyCopy, epoch, dev, AppVersionName)
	if err != nil {
		return SignedRequest{}, err
	}

	return assembleSignedRequest(fullURL, bodyCopy, rticket, sigHeaders), nil
}

func buildSignedURL(endpoint string, body []byte, extraParams []QueryKV, dev Device, now time.Time) (string, int64, uint32) {
	epoch := uint32(now.Unix())
	baseMs := now.UnixMilli()

	var rticket int64
	var fullURL string

	for x := int64(0); x < 32; x++ {
		rticket = baseMs + x
		pairs := make([]QueryKV, 0, 30+len(extraParams))
		pairs = append(pairs,
			QueryKV{"ac", "wifi"},
			QueryKV{"channel", "update_64"},
			QueryKV{"aid", "8662"},
			QueryKV{"app_name", "novelread"},
			QueryKV{"version_code", AppVersionCode},
			QueryKV{"version_name", AppVersionName},
			QueryKV{"device_platform", "android"},
			QueryKV{"os", "android"},
			QueryKV{"ssmix", "a"},
			QueryKV{"device_type", "25053RT47C"},
			QueryKV{"device_brand", "Redmi"},
			QueryKV{"language", "zh"},
			QueryKV{"os_api", "36"},
			QueryKV{"os_version", "16"},
			QueryKV{"manifest_version_code", AppVersionCode},
			QueryKV{"resolution", "1280*2772"},
			QueryKV{"dpi", "520"},
			QueryKV{"update_version_code", AppVersionCode},
			QueryKV{"host_abi", "arm64-v8a"},
			QueryKV{"dragon_device_type", "phone"},
			QueryKV{"pv_player", AppVersionCode},
			QueryKV{"compliance_status", "0"},
			QueryKV{"need_personal_recommend", "1"},
			QueryKV{"player_so_load", "1"},
			QueryKV{"is_android_pad_screen", "0"},
			QueryKV{"iid", dev.IID},
			QueryKV{"device_id", dev.DeviceID},
			QueryKV{"cdid", dev.CDID},
		)
		pairs = append(pairs, extraParams...)
		pairs = append(pairs,
			QueryKV{"ts", strconv.FormatUint(uint64(epoch), 10)},
			QueryKV{"_rticket", strconv.FormatInt(rticket, 10)},
		)
		qs := EncodeQuery(pairs)
		fullURL = endpoint + "?" + qs
		if CheckSelectorMod3(fullURL, body, epoch) != 1 {
			break
		}
	}
	return fullURL, rticket, epoch
}

func assembleSignedRequest(fullURL string, bodyCopy []byte, rticket int64, sigHeaders SignHeaders) SignedRequest {
	return assembleSignedRequestWith(fullURL, bodyCopy, rticket, sigHeaders, AppUserAgent, "application/json; charset=UTF-8")
}

func assembleSignedRequestWith(fullURL string, bodyCopy []byte, rticket int64, sigHeaders SignHeaders, userAgent, contentType string) SignedRequest {
	headers := map[string]string{
		"User-Agent":                userAgent,
		"Accept":                    "application/json; charset=utf-8,application/x-protobuf",
		"Content-Type":              contentType,
		"x-xs-from-web":             "0",
		"x-ss-req-ticket":           strconv.FormatInt(rticket, 10),
		"x-tt-request-tag":          "t=0;n=0",
		"sdk-version":               "2",
		"passport-sdk-version":      "50561",
		"x-vc-bdturing-sdk-version": "3.7.2.cn",
		"x-tt-dt":                   "",
	}
	for k, v := range sigHeaders.Map() {
		headers[k] = v
	}
	if len(bodyCopy) > 0 {
		sum := md5.Sum(bodyCopy)
		headers["x-ss-stub"] = strings.ToUpper(hex.EncodeToString(sum[:]))
	}

	return SignedRequest{
		URL:     fullURL,
		Headers: headers,
		Body:    bodyCopy,
	}
}
