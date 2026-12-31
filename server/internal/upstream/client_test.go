package upstream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"mioreel-gateway/server/internal/signer"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestQuoteLongJSONIDs(t *testing.T) {
	raw := `{"series_id":7701678491724418073,"id":1234567890123456789,"short":42}`
	got := QuoteLongJSONIDs(raw)
	want := `{"series_id":"7701678491724418073","id":"1234567890123456789","short":42}`
	if got != want {
		t.Fatalf("QuoteLongJSONIDs mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestClientSecurityAndRedirects(t *testing.T) {
	cli := NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "redirect_post") {
			return &http.Response{
				StatusCode: 302,
				Header:     http.Header{"Location": []string{"https://reading.snssdk.com/other"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		if strings.Contains(r.URL.Path, "redirect_evil") {
			return &http.Response{
				StatusCode: 302,
				Header:     http.Header{"Location": []string{"https://evil.example.com/steal"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`{"code":0}`)),
		}, nil
	}))

	// Disallowed initial host
	_, err := cli.DoText(context.Background(), "GET", "https://evil.example.com/api", nil, nil, time.Now().Add(5*time.Second))
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Code != "SECURITY_BLOCKED" {
		t.Fatalf("expected SECURITY_BLOCKED for bad host, got %v", err)
	}

	// POST 302 redirect must fail with SECURITY_BLOCKED
	_, err = cli.DoText(context.Background(), "POST", "https://reading.snssdk.com/redirect_post", nil, []byte("{}"), time.Now().Add(5*time.Second))
	if !errors.As(err, &ue) || ue.Code != "SECURITY_BLOCKED" {
		t.Fatalf("expected SECURITY_BLOCKED on POST redirect, got %v", err)
	}

	// GET redirect to evil host must fail with SECURITY_BLOCKED
	_, err = cli.DoText(context.Background(), "GET", "https://reading.snssdk.com/redirect_evil", nil, nil, time.Now().Add(5*time.Second))
	if !errors.As(err, &ue) || ue.Code != "SECURITY_BLOCKED" {
		t.Fatalf("expected SECURITY_BLOCKED on evil redirect, got %v", err)
	}
}

func TestDetailLegacyFallbackCachingAndDirectoryFallback(t *testing.T) {
	prof := signer.BuiltInProfile(signer.CryptoRand{})
	dev := signer.Device{
		IID:      "4069772115858074",
		DeviceID: "4069772115853978",
		CDID:     "5ecfd14f-e6e9-42f8-89ac-bb8e9ab842aa",
	}

	// 1. v5 empty body -> legacy v3 succeeds and caches legacy preference; single-series 101000 falls back to directory/all_items without clearing legacy cache
	var calls []string
	var multiCallCount int
	cli := NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Host+r.URL.Path)
		switch r.URL.Path {
		case "/novel/player/multi_video_detail/v1/":
			multiCallCount++
			rawBody, _ := io.ReadAll(r.Body)
			var reqBody struct {
				SeriesID string `json:"series_id"`
			}
			_ = json.Unmarshal(rawBody, &reqBody)
			// First call uses v5 (short x-medusa ~272 chars); simulate empty body
			if multiCallCount == 1 {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			// Legacy v3 x-medusa is much longer (~600+ chars)
			if len(r.Header.Get("x-medusa")) < 400 {
				t.Fatalf("expected legacy v3 x-medusa on call %d, got len=%d", multiCallCount, len(r.Header.Get("x-medusa")))
			}
			if reqBody.SeriesID == "7683364678067555306" {
				return &http.Response{
					StatusCode: 200,
					Body:       io.NopCloser(strings.NewReader(`{"code":101000,"message":"数据异常"}`)),
				}, nil
			}
			resp, _ := json.Marshal(map[string]any{
				"code": 0,
				"data": map[string]any{
					reqBody.SeriesID: map[string]any{
						"video_data": map[string]any{
							"series_id_str": reqBody.SeriesID,
							"series_title":  "老签名剧-" + reqBody.SeriesID[len(reqBody.SeriesID)-3:],
							"content_type":  1004,
							"episode_cnt":   1,
							"video_list":    []map[string]any{{"vid": "7683364678067555391"}},
						},
					},
				},
			})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(resp)))}, nil
		case "/reading/bookapi/directory/all_items/v":
			if r.URL.Query().Get("book_id") != "7683364678067555306" || r.URL.Query().Get("book_type") != "2" {
				t.Fatalf("unexpected directory query: %s", r.URL.RawQuery)
			}
			return &http.Response{
				StatusCode: 200,
				Body: io.NopCloser(strings.NewReader(`{
					"code":0,
					"data":{
						"book_info":{"book_id":"7683364678067555306","book_name":"目录救回剧","thumb_url":"https://p3.example.com/c.jpg","abstract":"简介","serial_count":"2"},
						"item_data_list":[{"item_id":"7683364678067555331","title":"第1集"},{"item_id":"7683364678067555332","title":"第2集"}]
					}
				}`)),
			}, nil
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	}))
	hg := NewHongguoClient(cli, nil)

	d1, err := hg.FetchDetailRaw(context.Background(), prof, dev, "7683364678067555301", time.Now().Add(10*time.Second))
	if err != nil || d1.SeriesTitle != "老签名剧-301" || int(d1.ContentType) != 1004 {
		t.Fatalf("first detail failed: err=%v d=%+v", err, d1)
	}
	d2, err := hg.FetchDetailRaw(context.Background(), prof, dev, "7683364678067555306", time.Now().Add(10*time.Second))
	if err != nil || d2.SeriesTitle != "目录救回剧" || len(d2.VideoList) != 2 {
		t.Fatalf("101000 directory fallback failed: err=%v d=%+v", err, d2)
	}
	d3, err := hg.FetchDetailRaw(context.Background(), prof, dev, "7683364678067555307", time.Now().Add(10*time.Second))
	if err != nil || d3.SeriesTitle != "老签名剧-307" {
		t.Fatalf("third detail failed: err=%v d=%+v", err, d3)
	}
	// Expected call trace:
	// d1: reading multi_video_detail (v5 empty) + reading multi_video_detail (legacy OK)
	// d2: reading multi_video_detail (legacy 101000) + reading directory/all_items (OK)
	// d3: reading multi_video_detail (legacy OK directly, cache preserved!)
	wantCalls := []string{
		"reading.snssdk.com/novel/player/multi_video_detail/v1/",
		"reading.snssdk.com/novel/player/multi_video_detail/v1/",
		"reading.snssdk.com/novel/player/multi_video_detail/v1/",
		"reading.snssdk.com/reading/bookapi/directory/all_items/v",
		"reading.snssdk.com/novel/player/multi_video_detail/v1/",
	}
	if strings.Join(calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("unexpected call trace:\ngot:  %v\nwant: %v", calls, wantCalls)
	}

	// 2. Non-101000 business rejection does NOT retry or fallback
	var rejCalls int
	rejCli := NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rejCalls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":403}`))}, nil
	}))
	hgRej := NewHongguoClient(rejCli, nil)
	_, err = hgRej.FetchDetailRaw(context.Background(), prof, dev, "7683364678067555390", time.Now().Add(10*time.Second))
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Code != "DETAIL_REJECTED" || rejCalls != 1 {
		t.Fatalf("expected immediate DETAIL_REJECTED with 1 call, got err=%v calls=%d", err, rejCalls)
	}
}

func TestVideoModelBookAPIStripMedusaAndPostFallback(t *testing.T) {
	prof := signer.BuiltInProfile(signer.CryptoRand{})
	dev := signer.Device{
		IID:      "4069772115858074",
		DeviceID: "4069772115853978",
		CDID:     "5ecfd14f-e6e9-42f8-89ac-bb8e9ab842aa",
	}
	vid := "7345678901234568001"
	media := "https://fixture.qznovelvod.com/test.mp4"

	type reqRec struct {
		method    string
		host      string
		path      string
		hasMedusa bool
	}
	var log []reqRec
	var totalCalls int

	// All 2 v5 requests and 5 stripped video_tab requests return empty -> 8th video_tab sends x-medusa and succeeds!
	cli := NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		totalCalls++
		log = append(log, reqRec{
			method:    r.Method,
			host:      r.URL.Host,
			path:      r.URL.Path,
			hasMedusa: r.Header.Get("x-medusa") != "",
		})
		if r.URL.Path == "/novel/player/multi_video_model/player/v1" {
			if r.Method != http.MethodPost {
				t.Fatalf("v5 call %d must be POST, got %s", totalCalls, r.Method)
			}
			if r.Header.Get("Content-Encoding") != "gzip" {
				t.Fatalf("v5 call %d missing Content-Encoding: gzip", totalCalls)
			}
			if r.Header.Get("User-Agent") != signer.PlaybackV5UserAgent {
				t.Fatalf("v5 call %d wrong User-Agent: %s", totalCalls, r.Header.Get("User-Agent"))
			}
			if r.Header.Get("x-medusa") == "" {
				t.Fatalf("v5 call %d should include x-medusa", totalCalls)
			}
			body, _ := io.ReadAll(r.Body)
			if len(body) < 2 || body[0] != 0x1f || body[1] != 0x8b {
				t.Fatalf("v5 call %d body is not a gzip stream", totalCalls)
			}
			if r.URL.Query().Get("version_code") != "74332" {
				t.Fatalf("v5 call %d must carry version_code=74332, got %s", totalCalls, r.URL.RawQuery)
			}
			if _, ok := r.URL.Query()["ts"]; ok {
				t.Fatalf("v5 call %d query must not carry ts", totalCalls)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if totalCalls <= 7 {
			if r.Header.Get("x-medusa") != "" {
				t.Fatalf("call %d should omit x-medusa", totalCalls)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if r.Header.Get("x-medusa") == "" {
			t.Fatalf("call %d should include x-medusa", totalCalls)
		}
		inner, _ := json.Marshal(map[string]any{
			"video_list": map[string]any{
				"main": map[string]any{
					"main_url":   base64.StdEncoding.EncodeToString([]byte(media)),
					"codec_type": "h264",
					"definition": "1080p",
				},
			},
		})
		outer, _ := json.Marshal(map[string]any{
			"code": 0,
			"data": map[string]any{
				"video_model_data": map[string]any{
					vid: map[string]any{"video_model": string(inner)},
				},
			},
		})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(outer)))}, nil
	}))
	hg := NewHongguoClient(cli, nil)
	model, _, err := hg.FetchVideoModelWithContentType(context.Background(), prof, dev, vid, 1, time.Now().Add(10*time.Second))
	if err != nil || model == nil || len(model.VideoList) != 1 {
		t.Fatalf("FetchVideoModelWithContentType failed: err=%v model=%+v", err, model)
	}
	if len(log) != 8 || log[0].host != "api5-normal-sinfonlinea.fqnovel.com" || log[0].method != "POST" ||
		log[1].host != "reading.snssdk.com" || log[1].method != "POST" ||
		log[2].host != "reading.snssdk.com" || log[2].method != "GET" ||
		log[3].host != "api5-normal-sinfonlineb.fqnovel.com" ||
		log[4].host != "api5-normal-sinfonlinea.fqnovel.com" ||
		log[5].host != "api5-normal-sinfonlinec.fqnovel.com" ||
		log[6].host != "api5-normal.fqnovel.com" || !log[7].hasMedusa {
		t.Fatalf("unexpected video_tab retry log: %+v", log)
	}

	// Next call uses sticky preferred route (call 8) directly in 1 request
	log = nil
	model2, _, err := hg.FetchVideoModelWithContentType(context.Background(), prof, dev, vid, 1, time.Now().Add(10*time.Second))
	if err != nil || model2 == nil || len(log) != 1 || !log[0].hasMedusa {
		t.Fatalf("expected sticky route hit in 1 call with x-medusa, got err=%v log=%+v", err, log)
	}

	// ResetPreferredRoute clears sticky route so subsequent call starts from route 0 again
	hg.ResetPreferredRoute()
	log = nil
	totalCalls = 0
	model3, _, err := hg.FetchVideoModelWithContentType(context.Background(), prof, dev, vid, 1, time.Now().Add(10*time.Second))
	if err != nil || model3 == nil || len(log) != 8 || log[0].host != "api5-normal-sinfonlinea.fqnovel.com" {
		t.Fatalf("expected full route scan after ResetPreferredRoute, got err=%v log=%+v", err, log)
	}

	// Verify POST fallback passes contentType=1004 to both multi_video_model and single video_model
	var sawMultiCT, sawSingleCT bool
	cliPost := NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/reading/bookapi/video_tab/multi_video_model/v" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		rawBody, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(rawBody, &payload)
		if r.URL.Path == "/novel/player/multi_video_model/v1/" {
			m, _ := payload["mixed_video_id_map"].(map[string]any)
			if _, ok := m["1004"]; ok {
				sawMultiCT = true
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if r.URL.Path == "/novel/player/video_model/v1/" {
			if ct, ok := payload["content_type"].(float64); ok && int(ct) == 1004 {
				sawSingleCT = true
			}
			inner, _ := json.Marshal(map[string]any{
				"video_list": map[string]any{
					"main": map[string]any{
						"main_url":   base64.StdEncoding.EncodeToString([]byte(media)),
						"codec_type": "h264",
					},
				},
			})
			outer, _ := json.Marshal(map[string]any{
				"code": 0,
				"data": map[string]any{"video_model": string(inner)},
			})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(outer)))}, nil
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
	}))
	hgPost := NewHongguoClient(cliPost, nil)
	if _, _, err := hgPost.FetchVideoModelWithContentType(context.Background(), prof, dev, vid, 1004, time.Now().Add(10*time.Second)); err != nil {
		t.Fatalf("POST fallback failed: %v", err)
	}
	if !sawMultiCT || !sawSingleCT {
		t.Fatalf("expected contentType=1004 on multi and single fallback, got multi=%v single=%v", sawMultiCT, sawSingleCT)
	}
}
