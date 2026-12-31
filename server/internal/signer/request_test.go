package signer

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// Golden data recorded from tools/golden/reference-hongguo-v26.js running through
// tools/golden/hongguo_host.js against the live v5 playback route (2026-12-31).
const v5GoldenBodyJSON = `{"biz_param":{"detail_page_version":0,"device_level":1,"disable_digg_stat":false,"disable_video_relate_book":false,"need_all_video_definition":true,"need_mp4_align":false,"use_os_player":false,"use_server_dns":false,"video_platform":1024},"mixed_video_id_map":{"1":["7722069215976377406"]},"dr_scene":"player"}`

const v5GoldenBodyBase64 = `H4sIAAAAAAAAAwE2Acn+eyJiaXpfcGFyYW0iOnsiZGV0YWlsX3BhZ2VfdmVyc2lvbiI6MCwiZGV2aWNlX2xldmVsIjoxLCJkaXNhYmxlX2RpZ2dfc3RhdCI6ZmFsc2UsImRpc2FibGVfdmlkZW9fcmVsYXRlX2Jvb2siOmZhbHNlLCJuZWVkX2FsbF92aWRlb19kZWZpbml0aW9uIjp0cnVlLCJuZWVkX21wNF9hbGlnbiI6ZmFsc2UsInVzZV9vc19wbGF5ZXIiOmZhbHNlLCJ1c2Vfc2VydmVyX2RucyI6ZmFsc2UsInZpZGVvX3BsYXRmb3JtIjoxMDI0fSwibWl4ZWRfdmlkZW9faWRfbWFwIjp7IjEiOlsiNzcyMjA2OTIxNTk3NjM3NzQwNiJdfSwiZHJfc2NlbmUiOiJwbGF5ZXIifdbrI3w2AQAA`

const v5GoldenURL = "https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1?device_platform=android&os=android&ssmix=a&_rticket=1798687506444&cdid=b8aee717-ca5b-4881-841e-1e593b6e0f64&channel=update_64&aid=8662&app_name=novelread&version_code=74332&version_name=7.4.3.32&manifest_version_code=74332&update_version_code=74332&resolution=1280*2772&dpi=520&device_type=25053RT47C&device_brand=Redmi&language=zh&os_api=36&os_version=16&ac=wifi&host_abi=arm64-v8a&dragon_device_type=phone&pv_player=74332&compliance_status=0&need_personal_recommend=1&player_so_load=1&is_android_pad_screen=0&iid=2248928034561099&device_id=2248928034557003"

func TestGzipStoredDeflateMatchesReference(t *testing.T) {
	want, err := base64.StdEncoding.DecodeString(v5GoldenBodyBase64)
	if err != nil {
		t.Fatalf("decode golden gzip: %v", err)
	}
	got := GzipStoredDeflate([]byte(v5GoldenBodyJSON))
	if !bytes.Equal(got, want) {
		t.Fatalf("gzip bytes diverge from reference:\ngot  %x\nwant %x", got, want)
	}
}

func TestBuildV5SignedRequestShape(t *testing.T) {
	prof := BuiltInProfile(CryptoRand{})
	dev := Device{
		IID:      "2248928034561099",
		DeviceID: "2248928034557003",
		CDID:     "b8aee717-ca5b-4881-841e-1e593b6e0f64",
	}
	now := time.UnixMilli(1798687506444)

	pairs := []QueryKV{
		{Key: "device_platform", Value: "android"},
		{Key: "os", Value: "android"},
		{Key: "ssmix", Value: "a"},
		{Key: "_rticket", Value: ""},
		{Key: "cdid", Value: dev.CDID},
		{Key: "channel", Value: "update_64"},
		{Key: "aid", Value: "8662"},
		{Key: "app_name", Value: "novelread"},
		{Key: "version_code", Value: PlaybackV5VersionCode},
		{Key: "version_name", Value: PlaybackV5VersionName},
		{Key: "manifest_version_code", Value: PlaybackV5VersionCode},
		{Key: "update_version_code", Value: PlaybackV5VersionCode},
		{Key: "resolution", Value: "1280*2772"},
		{Key: "dpi", Value: "520"},
		{Key: "device_type", Value: "25053RT47C"},
		{Key: "device_brand", Value: "Redmi"},
		{Key: "language", Value: "zh"},
		{Key: "os_api", Value: "36"},
		{Key: "os_version", Value: "16"},
		{Key: "ac", Value: "wifi"},
		{Key: "host_abi", Value: "arm64-v8a"},
		{Key: "dragon_device_type", Value: "phone"},
		{Key: "pv_player", Value: PlaybackV5VersionCode},
		{Key: "compliance_status", Value: "0"},
		{Key: "need_personal_recommend", Value: "1"},
		{Key: "player_so_load", Value: "1"},
		{Key: "is_android_pad_screen", Value: "0"},
		{Key: "iid", Value: dev.IID},
		{Key: "device_id", Value: dev.DeviceID},
	}

	signed, err := BuildV5SignedRequest(prof, []byte(v5GoldenBodyJSON),
		"https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1",
		pairs, dev, now)
	if err != nil {
		t.Fatalf("BuildV5SignedRequest: %v", err)
	}
	if signed.URL != v5GoldenURL {
		t.Fatalf("URL mismatch:\ngot  %s\nwant %s", signed.URL, v5GoldenURL)
	}
	if signed.Headers["Content-Encoding"] != "gzip" {
		t.Fatalf("missing Content-Encoding: gzip")
	}
	if signed.Headers["User-Agent"] != PlaybackV5UserAgent {
		t.Fatalf("wrong v5 User-Agent: %s", signed.Headers["User-Agent"])
	}
	if !strings.Contains(signed.URL, "_rticket=1798687506444") {
		t.Fatalf("rticket not pinned to golden ms: %s", signed.URL)
	}
}
