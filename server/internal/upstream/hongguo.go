package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mioreel-gateway/server/internal/observability"
	"mioreel-gateway/server/internal/resolver"
	"mioreel-gateway/server/internal/signer"
)

// DefaultUpstreamOrigins lists the upstream API origins in fallback order.
var DefaultUpstreamOrigins = []string{
	"https://reading.snssdk.com",
	"https://api5-normal-sinfonlineb.fqnovel.com",
	"https://api5-normal-sinfonlinea.fqnovel.com",
	"https://api5-normal-sinfonlinec.fqnovel.com",
	"https://api5-normal.fqnovel.com",
}

// AppModelRoute describes one video_model upstream route.
type AppModelRoute struct {
	URL         string
	Single      bool
	BookAPI     bool
	V5          bool
	StripMedusa bool
}

func (r AppModelRoute) sameAs(other AppModelRoute) bool {
	return r.URL == other.URL &&
		r.Single == other.Single &&
		r.BookAPI == other.BookAPI &&
		r.V5 == other.V5 &&
		r.StripMedusa == other.StripMedusa
}

// DefaultAppModelRoutes matches reference-hongguo-v26.js appModelRoutes (REF L303227):
// 1-2:   POST /novel/player/multi_video_model/player/v1 v5 channel (gzip body, ordered pairs)
// 3-7:   GET /reading/bookapi/video_tab/multi_video_model/v (x-medusa stripped except primary)
// 8:     GET /reading/bookapi/video_tab/multi_video_model/v with x-medusa on primary origin
// 9-11:  POST /novel/player/multi_video_model/v1/ and /video_model/v1/ legacy fallbacks
// sinfonlinec entries extend the v26 route list with the extra IDC shard used by this gateway.
var DefaultAppModelRoutes = []AppModelRoute{
	{URL: "https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1", V5: true},
	{URL: "https://reading.snssdk.com/novel/player/multi_video_model/player/v1", V5: true},
	{URL: "https://reading.snssdk.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: true},
	{URL: "https://api5-normal-sinfonlineb.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: true},
	{URL: "https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: true},
	{URL: "https://api5-normal-sinfonlinec.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: true},
	{URL: "https://api5-normal.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: true},
	{URL: "https://reading.snssdk.com/reading/bookapi/video_tab/multi_video_model/v", BookAPI: true, StripMedusa: false},
	{URL: "https://api5-normal-sinfonlineb.fqnovel.com/novel/player/multi_video_model/v1/", Single: false},
	{URL: "https://reading.snssdk.com/novel/player/video_model/v1/", Single: true},
	{URL: "https://api5-normal.fqnovel.com/novel/player/multi_video_model/v1/", Single: false},
}

var allowedDiscoveryPaths = map[string]struct{}{
	"/reading/bookapi/search/cue/v":           {},
	"/reading/bookapi/search/suggest/v":       {},
	"/reading/bookapi/plan/v":                 {},
	"/reading/bookapi/bookmall/tab/v":         {},
	"/reading/bookapi/bookmall/cell/change/v": {},
	"/reading/bookapi/directory/all_items/v":  {},
	"/reading/bookapi/multi-detail/v1/":       {},
	"/reading/user/subscribe/list/v":          {},
}

// HongguoClient wraps all signed Hongguo API calls, route fallback, and health tracking.
type HongguoClient struct {
	http    *Client
	metrics *observability.Metrics

	mu                 sync.RWMutex
	preferredRoute     *AppModelRoute
	preferredUntil     time.Time
	preferLegacyDetail bool
	lastSuccessAt      time.Time
	consecutiveFailed  int64
}

func NewHongguoClient(httpClient *Client, metrics *observability.Metrics) *HongguoClient {
	if httpClient == nil {
		httpClient = NewClient()
	}
	return &HongguoClient{
		http:    httpClient,
		metrics: metrics,
	}
}

func (c *HongguoClient) HealthStats() (lastSuccessAt time.Time, consecutiveFailures int64) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSuccessAt, c.consecutiveFailed
}

func (c *HongguoClient) recordSuccess() {
	c.mu.Lock()
	c.lastSuccessAt = time.Now().UTC()
	c.consecutiveFailed = 0
	c.mu.Unlock()
}

func (c *HongguoClient) recordFailure() {
	c.mu.Lock()
	c.consecutiveFailed++
	c.mu.Unlock()
}

func (c *HongguoClient) orderedRoutes() []AppModelRoute {
	c.mu.RLock()
	pref := c.preferredRoute
	until := c.preferredUntil
	c.mu.RUnlock()

	if pref == nil || !time.Now().Before(until) {
		return append([]AppModelRoute(nil), DefaultAppModelRoutes...)
	}
	out := make([]AppModelRoute, 0, len(DefaultAppModelRoutes))
	out = append(out, *pref)
	for _, r := range DefaultAppModelRoutes {
		if !r.sameAs(*pref) {
			out = append(out, r)
		}
	}
	return out
}

func (c *HongguoClient) setPreferredRoute(r AppModelRoute) {
	c.mu.Lock()
	cp := r
	c.preferredRoute = &cp
	c.preferredUntil = time.Now().Add(30 * time.Minute)
	c.mu.Unlock()
}

func (c *HongguoClient) clearPreferredRoute(r AppModelRoute) {
	c.mu.Lock()
	if c.preferredRoute != nil && c.preferredRoute.sameAs(r) {
		c.preferredRoute = nil
		c.preferredUntil = time.Time{}
	}
	c.mu.Unlock()
}

// ResetPreferredRoute clears any cached sticky video_model route (e.g. after rotating the guest device).
func (c *HongguoClient) ResetPreferredRoute() {
	c.mu.Lock()
	c.preferredRoute = nil
	c.preferredUntil = time.Time{}
	c.mu.Unlock()
}

func (c *HongguoClient) isPreferLegacyDetail() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.preferLegacyDetail
}

func (c *HongguoClient) setPreferLegacyDetail(v bool) {
	c.mu.Lock()
	c.preferLegacyDetail = v
	c.mu.Unlock()
}

type bizParam struct {
	DetailPageVersion      int  `json:"detail_page_version"`
	DeviceLevel            int  `json:"device_level"`
	DisableDiggStat        bool `json:"disable_digg_stat"`
	NeedAllVideoDefinition bool `json:"need_all_video_definition"`
	NeedMP4Align           bool `json:"need_mp4_align"`
	UseOSPlayer            bool `json:"use_os_player"`
	UseServerDNS           bool `json:"use_server_dns"`
	VideoPlatform          int  `json:"video_platform"`
}

func defaultBizParam() bizParam {
	return bizParam{
		DetailPageVersion:      0,
		DeviceLevel:            3,
		DisableDiggStat:        false,
		NeedAllVideoDefinition: true,
		NeedMP4Align:           false,
		UseOSPlayer:            false,
		UseServerDNS:           false,
		VideoPlatform:          1024,
	}
}

// REF L306821: the v5 channel posts device_level 1 plus disable_video_relate_book.
type v5BizParam struct {
	DetailPageVersion      int  `json:"detail_page_version"`
	DeviceLevel            int  `json:"device_level"`
	DisableDiggStat        bool `json:"disable_digg_stat"`
	DisableVideoRelateBook bool `json:"disable_video_relate_book"`
	NeedAllVideoDefinition bool `json:"need_all_video_definition"`
	NeedMP4Align           bool `json:"need_mp4_align"`
	UseOSPlayer            bool `json:"use_os_player"`
	UseServerDNS           bool `json:"use_server_dns"`
	VideoPlatform          int  `json:"video_platform"`
}

func defaultV5BizParam() v5BizParam {
	return v5BizParam{
		DetailPageVersion:      0,
		DeviceLevel:            1,
		DisableDiggStat:        false,
		DisableVideoRelateBook: false,
		NeedAllVideoDefinition: true,
		NeedMP4Align:           false,
		UseOSPlayer:            false,
		UseServerDNS:           false,
		VideoPlatform:          1024,
	}
}

// playbackV5Pairs implements buildPlaybackV5Pairs (REF L304749): the ordered query pair list
// for the v5 route, keyed with the v5 version code and carrying no ts parameter.
func playbackV5Pairs(dev signer.Device) []signer.QueryKV {
	return []signer.QueryKV{
		{Key: "device_platform", Value: "android"},
		{Key: "os", Value: "android"},
		{Key: "ssmix", Value: "a"},
		{Key: "_rticket", Value: ""},
		{Key: "cdid", Value: dev.CDID},
		{Key: "channel", Value: "update_64"},
		{Key: "aid", Value: "8662"},
		{Key: "app_name", Value: "novelread"},
		{Key: "version_code", Value: signer.PlaybackV5VersionCode},
		{Key: "version_name", Value: signer.PlaybackV5VersionName},
		{Key: "manifest_version_code", Value: signer.PlaybackV5VersionCode},
		{Key: "update_version_code", Value: signer.PlaybackV5VersionCode},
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
		{Key: "pv_player", Value: signer.PlaybackV5VersionCode},
		{Key: "compliance_status", Value: "0"},
		{Key: "need_personal_recommend", Value: "1"},
		{Key: "player_so_load", Value: "1"},
		{Key: "is_android_pad_screen", Value: "0"},
		{Key: "iid", Value: dev.IID},
		{Key: "device_id", Value: dev.DeviceID},
	}
}

type videoModelResponse struct {
	Code    json.RawMessage            `json:"code"`
	CapCode json.RawMessage            `json:"Code"`
	Data    map[string]json.RawMessage `json:"data"`
}

type videoModelEntry struct {
	ExpireTime json.RawMessage `json:"expire_time"`
	VideoModel json.RawMessage `json:"video_model"`
}

func parseJSONCode(raws ...json.RawMessage) int64 {
	for _, r := range raws {
		if len(r) == 0 {
			continue
		}
		var n int64
		if err := json.Unmarshal(r, &n); err == nil {
			return n
		}
		var s string
		if err := json.Unmarshal(r, &s); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				return v
			}
		}
	}
	return 0
}

func parseJSONInt64(r json.RawMessage) int64 {
	var n int64
	if err := json.Unmarshal(r, &n); err == nil {
		return n
	}
	var s string
	if err := json.Unmarshal(r, &s); err == nil {
		v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return v
	}
	return 0
}

// FetchVideoModel fetches a video model using the default content type (1).
func (c *HongguoClient) FetchVideoModel(ctx context.Context, prof *signer.Profile, dev signer.Device, videoID string, deadline time.Time) (*resolver.VideoModel, string, error) {
	return c.FetchVideoModelWithContentType(ctx, prof, dev, videoID, 1, deadline)
}

// FetchVideoModelWithContentType implements requestAppVideoModel with video_tab GET priority
// (stripping x-medusa across 4 origins first, then retrying with x-medusa) and POST fallback routes.
// Returns (model, routeHost, error).
func (c *HongguoClient) FetchVideoModelWithContentType(ctx context.Context, prof *signer.Profile, dev signer.Device, videoID string, contentType int, deadline time.Time) (*resolver.VideoModel, string, error) {
	if contentType <= 0 {
		contentType = 1
	}
	// REF L306821: 1003 collapses to 1001, and 1001/1006 skip the bookApi routes entirely.
	effectiveContentType := contentType
	if effectiveContentType == 1003 {
		effectiveContentType = 1001
	}
	skipBookAPI := effectiveContentType == 1001 || effectiveContentType == 1006
	mixedKey := strconv.Itoa(effectiveContentType)
	if effectiveContentType == 0 {
		mixedKey = "1004"
	}

	routes := c.orderedRoutes()
	var lastErr error

	for idx, route := range routes {
		if ctx.Err() != nil {
			return nil, "", &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		if route.BookAPI && skipBookAPI {
			continue
		}
		if idx > 0 && c.metrics != nil {
			c.metrics.IncUpstreamFallback()
		}

		routeHost := route.URL
		if u, err := url.Parse(route.URL); err == nil {
			routeHost = u.Host
		}

		var method string
		var signed signer.SignedRequest
		var err error
		if route.V5 {
			method = "POST"
			bodyPayload := map[string]any{
				"biz_param": defaultV5BizParam(),
				"mixed_video_id_map": map[string][]string{
					mixedKey: {videoID},
				},
				"dr_scene": "player",
			}
			bodyBytes, marshalErr := json.Marshal(bodyPayload)
			if marshalErr != nil {
				return nil, routeHost, &UpstreamError{Code: "INVALID_RESPONSE", Message: marshalErr.Error(), Err: marshalErr}
			}
			signed, err = signer.BuildV5SignedRequest(prof, bodyBytes, route.URL, playbackV5Pairs(dev), dev, time.Now())
			if err != nil {
				return nil, routeHost, err
			}
		} else if route.BookAPI {
			method = "GET"
			biz := defaultBizParam()
			query := []signer.QueryKV{
				{Key: "video_id", Value: videoID},
				{Key: "video_platform", Value: strconv.Itoa(biz.VideoPlatform)},
				{Key: "need_all_video_definition", Value: strconv.FormatBool(biz.NeedAllVideoDefinition)},
				{Key: "use_os_player", Value: strconv.FormatBool(biz.UseOSPlayer)},
				{Key: "device_level", Value: strconv.Itoa(biz.DeviceLevel)},
				{Key: "need_mp4_align", Value: strconv.FormatBool(biz.NeedMP4Align)},
			}
			signed, err = signer.BuildSignedRequest(prof, nil, route.URL, query, dev, time.Now())
			if err != nil {
				return nil, routeHost, err
			}
			// REF L308400: bookApi GET carries lc:101 alongside the (optionally stripped) signature headers.
			signed.Headers["lc"] = "101"
			if route.StripMedusa {
				delete(signed.Headers, "x-medusa")
			}
		} else {
			method = "POST"
			var bodyPayload any
			if route.Single {
				bodyPayload = map[string]any{
					"video_id":     videoID,
					"content_type": effectiveContentType,
					"biz_param":    defaultBizParam(),
				}
			} else {
				bodyPayload = map[string]any{
					"biz_param": defaultBizParam(),
					"mixed_video_id_map": map[string][]string{
						mixedKey: {videoID},
					},
				}
			}
			bodyBytes, marshalErr := json.Marshal(bodyPayload)
			if marshalErr != nil {
				return nil, routeHost, &UpstreamError{Code: "INVALID_RESPONSE", Message: marshalErr.Error(), Err: marshalErr}
			}
			signed, err = signer.BuildSignedRequest(prof, bodyBytes, route.URL, nil, dev, time.Now())
			if err != nil {
				return nil, routeHost, err
			}
		}

		perReqDeadline := time.Now().Add(3500 * time.Millisecond)
		if deadline.Before(perReqDeadline) {
			perReqDeadline = deadline
		}

		text, err := c.http.DoText(ctx, method, signed.URL, signed.Headers, signed.Body, perReqDeadline)
		if err != nil {
			lastErr = err
			if c.metrics != nil {
				var ue *UpstreamError
				code := "ERROR"
				if errors.As(err, &ue) {
					code = ue.Code
				}
				c.metrics.IncUpstreamRequest(routeHost, code)
			}
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, routeHost, err
			}
			c.clearPreferredRoute(route)
			continue
		}

		var resp videoModelResponse
		if err := json.Unmarshal([]byte(text), &resp); err != nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_model envelope parse failed", Err: err}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "INVALID_RESPONSE")
			}
			c.clearPreferredRoute(route)
			continue
		}

		bizCode := parseJSONCode(resp.CapCode, resp.Code)
		if bizCode != 0 {
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "BUSINESS_REJECTED")
			}
			c.recordFailure()
			return nil, routeHost, &UpstreamError{Code: "BUSINESS_REJECTED", Message: "upstream video_model rejected request"}
		}

		if resp.Data == nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_model missing data object"}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "INVALID_RESPONSE")
			}
			c.clearPreferredRoute(route)
			continue
		}

		// REF L309900: entry lookup order is entries[videoID] ?? entries[contentType][videoID] ?? entries["1004"][videoID].
		var entryRaw json.RawMessage
		if route.Single {
			entryRaw, _ = json.Marshal(resp.Data)
		} else {
			var entries map[string]json.RawMessage
			if route.BookAPI {
				if rawMap, ok := resp.Data["video_model_data"]; ok && len(rawMap) > 0 && string(rawMap) != "null" {
					if err := json.Unmarshal(rawMap, &entries); err != nil {
						entries = nil
					}
				}
			} else {
				entries = resp.Data
			}
			entryRaw = lookupVideoModelEntry(entries, videoID, strconv.Itoa(effectiveContentType))
		}
		if len(entryRaw) == 0 || string(entryRaw) == "null" {
			lastErr = &UpstreamError{Code: "MISSING_MODEL", Message: "missing entry for video_id"}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "MISSING_MODEL")
			}
			c.clearPreferredRoute(route)
			continue
		}

		var ent videoModelEntry
		if err := json.Unmarshal(entryRaw, &ent); err != nil || len(ent.VideoModel) == 0 || string(ent.VideoModel) == "null" {
			lastErr = &UpstreamError{Code: "MISSING_MODEL", Message: "missing video_model field"}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "MISSING_MODEL")
			}
			c.clearPreferredRoute(route)
			continue
		}

		model, err := decodeVideoModelField(ent.VideoModel)
		if err != nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "invalid video_model JSON", Err: err}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "INVALID_RESPONSE")
			}
			c.clearPreferredRoute(route)
			continue
		}
		if len(model.VideoList) == 0 && len(model.FallbackAPI) == 0 {
			lastErr = &UpstreamError{Code: "MISSING_MODEL", Message: "video_model missing video_list and fallback_api"}
			if c.metrics != nil {
				c.metrics.IncUpstreamRequest(routeHost, "MISSING_MODEL")
			}
			c.clearPreferredRoute(route)
			continue
		}

		entExp := parseJSONInt64(ent.ExpireTime)
		model.InternalExpiresAtMs = resolver.AppModelExpiry(model, entExp)

		c.setPreferredRoute(route)
		c.recordSuccess()
		if c.metrics != nil {
			c.metrics.IncUpstreamRequest(routeHost, "0")
		}
		return model, routeHost, nil
	}

	c.recordFailure()
	if ue, ok := lastErr.(*UpstreamError); ok {
		cp := *ue
		cp.RoutesExhausted = true
		return nil, "", &cp
	}
	return nil, "", &UpstreamError{Code: "ETIMEDOUT", Message: "all video_model routes timed out or exhausted", RoutesExhausted: true}
}

func lookupVideoModelEntry(entries map[string]json.RawMessage, videoID, contentTypeKey string) json.RawMessage {
	if len(entries) == 0 {
		return nil
	}
	if raw, ok := entries[videoID]; ok && len(raw) > 0 && string(raw) != "null" {
		return raw
	}
	for _, key := range []string{contentTypeKey, "1004"} {
		if raw, ok := entries[key]; ok && len(raw) > 0 && string(raw) != "null" {
			var bucket map[string]json.RawMessage
			if err := json.Unmarshal(raw, &bucket); err == nil {
				if entry, ok := bucket[videoID]; ok && len(entry) > 0 && string(entry) != "null" {
					return entry
				}
			}
		}
	}
	return nil
}

func decodeVideoModelField(raw json.RawMessage) (*resolver.VideoModel, error) {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, `"`) {
		var innerStr string
		if err := json.Unmarshal(raw, &innerStr); err != nil {
			return nil, err
		}
		trimmed = QuoteLongJSONIDs(innerStr)
	}
	var m resolver.VideoModel
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// FetchFallbackVideoModel implements the fallback_api path in oo() (REF L1082-1099).
func (c *HongguoClient) FetchFallbackVideoModel(ctx context.Context, fallbackRaw json.RawMessage, videoID string, deadline time.Time) (*resolver.VideoModel, error) {
	fbURL := extractFallbackURL(fallbackRaw)
	if fbURL == "" {
		return nil, &UpstreamError{Code: "MISSING_MODEL", Message: "empty fallback_api"}
	}
	validURL, err := resolver.ValidateAllowedURL(fbURL, UpstreamAPIDomains)
	if err != nil {
		if de, ok := err.(*resolver.DomainError); ok {
			return nil, &UpstreamError{Code: de.Code, Message: de.Message, Err: err}
		}
		return nil, &UpstreamError{Code: "SECURITY_BLOCKED", Message: err.Error(), Err: err}
	}

	u, err := url.Parse(validURL)
	if err != nil {
		return nil, &UpstreamError{Code: "INVALID_RESPONSE", Message: err.Error(), Err: err}
	}
	q := u.Query()
	q.Del("force_fids")
	q.Set("format_type", "mp4")
	q.Set("codec_type", "1")
	u.RawQuery = q.Encode()

	text, err := c.http.DoText(ctx, "GET", u.String(), map[string]string{"User-Agent": signer.AppUserAgent}, nil, deadline)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Code      json.RawMessage `json:"code"`
		CapCode   json.RawMessage `json:"Code"`
		VideoInfo *struct {
			Code    json.RawMessage      `json:"code"`
			CapCode json.RawMessage      `json:"Code"`
			Data    *resolver.VideoModel `json:"data"`
		} `json:"video_info"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, &UpstreamError{Code: "INVALID_RESPONSE", Message: "invalid fallback_api JSON", Err: err}
	}
	if parseJSONCode(parsed.CapCode, parsed.Code) != 0 {
		return nil, &UpstreamError{Code: "BUSINESS_REJECTED", Message: "fallback_api business rejected"}
	}
	if parsed.VideoInfo != nil && parseJSONCode(parsed.VideoInfo.CapCode, parsed.VideoInfo.Code) != 0 {
		return nil, &UpstreamError{Code: "BUSINESS_REJECTED", Message: "fallback_api video_info rejected"}
	}
	if parsed.VideoInfo == nil || parsed.VideoInfo.Data == nil {
		return nil, &UpstreamError{Code: "MISSING_MODEL", Message: "fallback_api missing video_info.data"}
	}
	return parsed.VideoInfo.Data, nil
}

func extractFallbackURL(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		// Might be JSON string containing {"fallback_api":"..."} or raw URL
		sTrim := strings.TrimSpace(s)
		if strings.HasPrefix(sTrim, "{") {
			var obj struct {
				FallbackAPI string `json:"fallback_api"`
			}
			if json.Unmarshal([]byte(sTrim), &obj) == nil && obj.FallbackAPI != "" {
				return obj.FallbackAPI
			}
		}
		return sTrim
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 {
		return strings.TrimSpace(arr[0])
	}
	var obj struct {
		FallbackAPI string `json:"fallback_api"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.FallbackAPI)
	}
	return ""
}

// AppDetailVideoData represents the parsed video_data from detail endpoints.
type AppDetailVideoData struct {
	SeriesID           string            `json:"series_id"`
	SeriesIDStr        string            `json:"series_id_str"`
	SeriesTitle        string            `json:"series_title"`
	SeriesName         string            `json:"series_name"`
	Title              string            `json:"title"`
	SeriesCover        string            `json:"series_cover"`
	Cover              string            `json:"cover"`
	SeriesIntro        string            `json:"series_intro"`
	VideoDesc          string            `json:"video_desc"`
	Intro              string            `json:"intro"`
	Desc               string            `json:"desc"`
	ContentType        resolver.FlexInt  `json:"content_type"`
	EpisodeCnt         resolver.FlexInt  `json:"episode_cnt"`
	AccessibleEpisodes resolver.FlexInt  `json:"accessible_episode_cnt"`
	AccessibleCount    resolver.FlexInt  `json:"accessible_count"`
	VideoList          []AppEpisodeEntry `json:"video_list"`
}

type AppEpisodeEntry struct {
	VID         string `json:"vid"`
	VideoID     string `json:"video_id"`
	Title       string `json:"title"`
	DisablePlay bool   `json:"disable_play"`
}

func (c *HongguoClient) doDetailCall(
	ctx context.Context,
	prof *signer.Profile,
	dev signer.Device,
	origin string,
	batch bool,
	useLegacy bool,
	payload []byte,
	seriesID string,
	deadline time.Time,
) (*AppDetailVideoData, int64, error) {
	path := "/novel/player/video_detail/v1/"
	if batch {
		path = "/novel/player/multi_video_detail/v1/"
	}

	var signed signer.SignedRequest
	var err error
	if useLegacy {
		signed, err = signer.BuildLegacySignedRequest(payload, origin+path, nil, dev, time.Now())
	} else {
		signed, err = signer.BuildSignedRequest(prof, payload, origin+path, nil, dev, time.Now())
	}
	if err != nil {
		return nil, 0, err
	}
	signed.Headers["lc"] = "101"

	perReqDeadline := time.Now().Add(4500 * time.Millisecond)
	if deadline.Before(perReqDeadline) {
		perReqDeadline = deadline
	}

	text, err := c.http.DoText(ctx, "POST", signed.URL, signed.Headers, signed.Body, perReqDeadline)
	if err != nil {
		return nil, 0, err
	}

	var env struct {
		Code    json.RawMessage            `json:"code"`
		CapCode json.RawMessage            `json:"Code"`
		Data    map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail parse failed", Err: err}
	}
	if bizCode := parseJSONCode(env.CapCode, env.Code); bizCode != 0 {
		return nil, bizCode, &UpstreamError{Code: "DETAIL_REJECTED", Message: "video_detail rejected"}
	}
	if env.Data == nil {
		return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail missing data"}
	}

	var vd *AppDetailVideoData
	if batch {
		rawEntry := env.Data[seriesID]
		if len(rawEntry) == 0 || string(rawEntry) == "null" {
			return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "multi_video_detail missing requested series_id"}
		}
		var wrapper struct {
			VideoData *AppDetailVideoData `json:"video_data"`
		}
		if err := json.Unmarshal(rawEntry, &wrapper); err != nil {
			return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "multi_video_detail entry parse failed", Err: err}
		}
		vd = wrapper.VideoData
	} else {
		rawVD := env.Data["video_data"]
		if len(rawVD) == 0 || string(rawVD) == "null" {
			return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail missing video_data"}
		}
		var parsedVD AppDetailVideoData
		if err := json.Unmarshal(rawVD, &parsedVD); err != nil {
			return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail video_data parse failed", Err: err}
		}
		vd = &parsedVD
	}

	if vd == nil {
		return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail missing video_data"}
	}
	if returnedID := firstStr(vd.SeriesIDStr, vd.SeriesID); returnedID != "" && returnedID != seriesID {
		return nil, 0, &UpstreamError{Code: "INVALID_RESPONSE", Message: "video_detail returned mismatched series_id"}
	}
	return vd, 0, nil
}

func (c *HongguoClient) fetchDirectoryAllItems(ctx context.Context, prof *signer.Profile, dev signer.Device, seriesID string, deadline time.Time) (*AppDetailVideoData, error) {
	params := []signer.QueryKV{
		{Key: "book_id", Value: seriesID},
		{Key: "book_type", Value: "2"},
	}
	var lastErr error
	for _, origin := range DefaultUpstreamOrigins {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		signed, err := signer.BuildSignedRequest(prof, nil, origin+"/reading/bookapi/directory/all_items/v", params, dev, time.Now())
		if err != nil {
			return nil, err
		}
		signed.Headers["lc"] = "101"

		perReqDeadline := time.Now().Add(4500 * time.Millisecond)
		if deadline.Before(perReqDeadline) {
			perReqDeadline = deadline
		}
		text, err := c.http.DoText(ctx, "GET", signed.URL, signed.Headers, nil, perReqDeadline)
		if err != nil {
			lastErr = err
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				return nil, err
			}
			continue
		}

		var env struct {
			Code    json.RawMessage `json:"code"`
			CapCode json.RawMessage `json:"Code"`
			Data    *struct {
				BookInfo *struct {
					BookID         string           `json:"book_id"`
					BookName       string           `json:"book_name"`
					ThumbURL       string           `json:"thumb_url"`
					Abstract       string           `json:"abstract"`
					BookAbstractV2 string           `json:"book_abstract_v2"`
					SerialCount    resolver.FlexInt `json:"serial_count"`
					ContentType    resolver.FlexInt `json:"content_type"`
				} `json:"book_info"`
				ItemDataList []struct {
					ItemID      string `json:"item_id"`
					Title       string `json:"title"`
					DisablePlay bool   `json:"disable_play"`
				} `json:"item_data_list"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "directory/all_items parse failed", Err: err}
			continue
		}
		if parseJSONCode(env.CapCode, env.Code) != 0 {
			return nil, &UpstreamError{Code: "DETAIL_REJECTED", Message: "directory/all_items rejected"}
		}
		if env.Data == nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "directory/all_items missing data"}
			continue
		}

		out := &AppDetailVideoData{
			SeriesID: seriesID,
		}
		if bi := env.Data.BookInfo; bi != nil {
			if bid := strings.TrimSpace(bi.BookID); bid != "" && bid != seriesID {
				lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "directory/all_items mismatched book_id"}
				continue
			}
			out.SeriesTitle = strings.TrimSpace(bi.BookName)
			out.SeriesCover = strings.TrimSpace(bi.ThumbURL)
			out.SeriesIntro = firstStr(bi.Abstract, bi.BookAbstractV2)
			out.EpisodeCnt = bi.SerialCount
			out.ContentType = bi.ContentType
		}
		for _, item := range env.Data.ItemDataList {
			vid := strings.TrimSpace(item.ItemID)
			if vid == "" {
				continue
			}
			out.VideoList = append(out.VideoList, AppEpisodeEntry{
				VID:         vid,
				VideoID:     vid,
				Title:       strings.TrimSpace(item.Title),
				DisablePlay: item.DisablePlay,
			})
		}
		if len(out.VideoList) == 0 && out.SeriesTitle == "" {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "directory/all_items returned empty series"}
			continue
		}
		return out, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &UpstreamError{Code: "ETIMEDOUT", Message: "directory/all_items timed out"}
}

// FetchDetailRaw fetches series detail with multi-route fallback:
// 1. POST /novel/player/multi_video_detail/v1/ (v5 signer, switching to cached legacy v3 signer on empty/recoverable response across 4 origins)
// 2. GET /reading/bookapi/directory/all_items/v (also used on single-series code 101000 rejection)
// 3. POST /novel/player/video_detail/v1/ fallback
func (c *HongguoClient) FetchDetailRaw(ctx context.Context, prof *signer.Profile, dev signer.Device, seriesID string, deadline time.Time) (*AppDetailVideoData, error) {
	payload, _ := json.Marshal(map[string]any{
		"series_id": seriesID,
		"biz_param": map[string]any{
			"video_id_type":       1,
			"source":              5,
			"detail_page_version": 0,
		},
	})

	var lastErr error
	var singleRejected101000 bool
	preferLegacy := c.isPreferLegacyDetail()

	// Phase 1: POST /novel/player/multi_video_detail/v1/
	if !preferLegacy {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if time.Now().Before(deadline) {
			vd, bizCode, err := c.doDetailCall(ctx, prof, dev, DefaultUpstreamOrigins[0], true, false, payload, seriesID, deadline)
			if err == nil {
				c.recordSuccess()
				return vd, nil
			}
			lastErr = err
			if bizCode == 101000 {
				singleRejected101000 = true
			} else if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
		}
	}

	if !singleRejected101000 {
		allLegacyRecoverableFailed := true
		for _, origin := range DefaultUpstreamOrigins {
			if ctx.Err() != nil {
				return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
			}
			if !time.Now().Before(deadline) {
				break
			}
			vd, bizCode, err := c.doDetailCall(ctx, prof, dev, origin, true, true, payload, seriesID, deadline)
			if err == nil {
				c.setPreferLegacyDetail(true)
				c.recordSuccess()
				return vd, nil
			}
			lastErr = err
			if bizCode == 101000 {
				singleRejected101000 = true
				allLegacyRecoverableFailed = false
				break
			}
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
		}
		if preferLegacy && allLegacyRecoverableFailed {
			c.setPreferLegacyDetail(false)
		}
	}

	// Phase 2: GET /reading/bookapi/directory/all_items/v
	if ctx.Err() == nil && time.Now().Before(deadline) {
		vd, err := c.fetchDirectoryAllItems(ctx, prof, dev, seriesID, deadline)
		if err == nil {
			c.recordSuccess()
			return vd, nil
		}
		if singleRejected101000 {
			c.recordFailure()
			return nil, lastErr
		}
		if !IsRecoverableModelError(err) {
			c.recordFailure()
			return nil, err
		}
		lastErr = err
	}

	// Phase 3: POST /novel/player/video_detail/v1/ fallback
	for _, origin := range DefaultUpstreamOrigins {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		for _, useLegacy := range []bool{false, true} {
			if !time.Now().Before(deadline) {
				break
			}
			vd, _, err := c.doDetailCall(ctx, prof, dev, origin, false, useLegacy, payload, seriesID, deadline)
			if err == nil {
				c.recordSuccess()
				return vd, nil
			}
			lastErr = err
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
		}
	}

	c.recordFailure()
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &UpstreamError{Code: "ETIMEDOUT", Message: "video_detail timed out"}
}

var webRouterJSONPattern = regexp.MustCompile(`window\._ROUTER_DATA\s*=\s*(\{.*?\})\s*;?\s*</script>`)

// FetchDetailWebFallback attempts to parse public hongguoduanju.com/detail?series_id=... if app detail fails.
func (c *HongguoClient) FetchDetailWebFallback(ctx context.Context, seriesID string) (*AppDetailVideoData, error) {
	body, err := c.http.FetchWebHTML(ctx, "https://hongguoduanju.com/detail?series_id="+url.QueryEscape(seriesID), map[string]string{
		"User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36",
		"Referer":    "https://hongguoduanju.com/",
	}, 8*time.Second)
	if err != nil {
		return nil, err
	}
	m := webRouterJSONPattern.FindStringSubmatch(body)
	if len(m) < 2 {
		return nil, &UpstreamError{Code: "MISSING_EPISODE", Message: "web detail missing router data"}
	}
	quoted := QuoteLongJSONIDs(m[1])
	var router struct {
		LoaderData map[string]json.RawMessage `json:"loaderData"`
	}
	if err := json.Unmarshal([]byte(quoted), &router); err != nil {
		return nil, err
	}
	for _, raw := range router.LoaderData {
		var ld struct {
			SeriesDetail *struct {
				SeriesName           string           `json:"series_name"`
				SeriesTitle          string           `json:"series_title"`
				Title                string           `json:"title"`
				SeriesCover          string           `json:"series_cover"`
				Cover                string           `json:"cover"`
				SeriesIntro          string           `json:"series_intro"`
				Intro                string           `json:"intro"`
				EpisodeCnt           resolver.FlexInt `json:"episode_cnt"`
				EpisodeTotalCnt      resolver.FlexInt `json:"episode_total_cnt"`
				AccessibleEpisodeCnt resolver.FlexInt `json:"accessible_episode_cnt"`
				VIDList              []string         `json:"vid_list"`
			} `json:"seriesDetail"`
			VideoDetail *struct {
				SeriesName           string           `json:"series_name"`
				SeriesTitle          string           `json:"series_title"`
				Title                string           `json:"title"`
				SeriesCover          string           `json:"series_cover"`
				Cover                string           `json:"cover"`
				SeriesIntro          string           `json:"series_intro"`
				Intro                string           `json:"intro"`
				EpisodeCnt           resolver.FlexInt `json:"episode_cnt"`
				AccessibleEpisodeCnt resolver.FlexInt `json:"accessible_episode_cnt"`
				VIDList              []string         `json:"vid_list"`
			} `json:"videoDetail"`
		}
		if json.Unmarshal(raw, &ld) != nil {
			continue
		}
		if ld.SeriesDetail != nil && len(ld.SeriesDetail.VIDList) > 0 {
			d := ld.SeriesDetail
			out := &AppDetailVideoData{
				SeriesID:           seriesID,
				SeriesTitle:        firstStr(d.SeriesTitle, d.SeriesName, d.Title),
				SeriesCover:        firstStr(d.SeriesCover, d.Cover),
				SeriesIntro:        firstStr(d.SeriesIntro, d.Intro),
				EpisodeCnt:         d.EpisodeCnt,
				AccessibleEpisodes: d.AccessibleEpisodeCnt,
			}
			for _, v := range d.VIDList {
				out.VideoList = append(out.VideoList, AppEpisodeEntry{VID: v, VideoID: v})
			}
			return out, nil
		}
		if ld.VideoDetail != nil && len(ld.VideoDetail.VIDList) > 0 {
			d := ld.VideoDetail
			out := &AppDetailVideoData{
				SeriesID:           seriesID,
				SeriesTitle:        firstStr(d.SeriesTitle, d.SeriesName, d.Title),
				SeriesCover:        firstStr(d.SeriesCover, d.Cover),
				SeriesIntro:        firstStr(d.SeriesIntro, d.Intro),
				EpisodeCnt:         d.EpisodeCnt,
				AccessibleEpisodes: d.AccessibleEpisodeCnt,
			}
			for _, v := range d.VIDList {
				out.VideoList = append(out.VideoList, AppEpisodeEntry{VID: v, VideoID: v})
			}
			return out, nil
		}
	}
	return nil, &UpstreamError{Code: "MISSING_EPISODE", Message: "web detail had no episodes"}
}

// FetchDiscoveryRaw implements fetchAppDiscoveryRaw with 4-origin fallback on recoverable errors.
func (c *HongguoClient) FetchDiscoveryRaw(ctx context.Context, prof *signer.Profile, dev signer.Device, path string, params []signer.QueryKV, deadline time.Time) (json.RawMessage, error) {
	if _, ok := allowedDiscoveryPaths[path]; !ok {
		return nil, &UpstreamError{Code: "SECURITY_BLOCKED", Message: "disallowed discovery path: " + path}
	}

	var lastErr error
	for _, origin := range DefaultUpstreamOrigins {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		signed, err := signer.BuildSignedRequest(prof, nil, origin+path, params, dev, time.Now())
		if err != nil {
			return nil, err
		}
		signed.Headers["lc"] = "101"

		perReqDeadline := time.Now().Add(9 * time.Second)
		if deadline.Before(perReqDeadline) {
			perReqDeadline = deadline
		}
		text, err := c.http.DoText(ctx, "GET", signed.URL, signed.Headers, nil, perReqDeadline)
		if err != nil {
			lastErr = err
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
			continue
		}

		var envelope struct {
			Code       json.RawMessage `json:"code"`
			StatusCode json.RawMessage `json:"status_code"`
		}
		if err := json.Unmarshal([]byte(text), &envelope); err != nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "discovery JSON invalid", Err: err}
			continue
		}
		if parseJSONCode(envelope.Code, envelope.StatusCode) != 0 {
			c.recordFailure()
			return nil, &UpstreamError{Code: "DISCOVERY_REJECTED", Message: "discovery business rejected"}
		}
		c.recordSuccess()
		return json.RawMessage(text), nil
	}

	c.recordFailure()
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &UpstreamError{Code: "ETIMEDOUT", Message: "discovery request timed out"}
}

// FetchSearchRaw implements co() with 4-origin fallback on recoverable errors.
func (c *HongguoClient) FetchSearchRaw(ctx context.Context, prof *signer.Profile, dev signer.Device, params []signer.QueryKV, deadline time.Time) (json.RawMessage, error) {
	var lastErr error
	for _, origin := range DefaultUpstreamOrigins {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		signed, err := signer.BuildSignedRequest(prof, nil, origin+"/reading/bookapi/search/tab/v", params, dev, time.Now())
		if err != nil {
			return nil, err
		}
		signed.Headers["lc"] = "101"

		perReqDeadline := time.Now().Add(9 * time.Second)
		if deadline.Before(perReqDeadline) {
			perReqDeadline = deadline
		}
		text, err := c.http.DoText(ctx, "GET", signed.URL, signed.Headers, nil, perReqDeadline)
		if err != nil {
			lastErr = err
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
			continue
		}

		var env struct {
			Code       json.RawMessage `json:"code"`
			SearchTabs json.RawMessage `json:"search_tabs"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			lastErr = &UpstreamError{Code: "INVALID_RESPONSE", Message: "search JSON invalid", Err: err}
			continue
		}
		if parseJSONCode(env.Code) != 0 || len(env.SearchTabs) == 0 || string(env.SearchTabs) == "null" {
			c.recordFailure()
			return nil, &UpstreamError{Code: "BUSINESS_REJECTED", Message: "search rejected"}
		}
		c.recordSuccess()
		return json.RawMessage(text), nil
	}

	c.recordFailure()
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &UpstreamError{Code: "ETIMEDOUT", Message: "search request timed out"}
}

// FetchDanmakuRaw implements so() with 4-origin fallback on recoverable errors.
func (c *HongguoClient) FetchDanmakuRaw(ctx context.Context, prof *signer.Profile, dev signer.Device, seriesID, videoID string, startMs, durationMs int64, cursor string, deadline time.Time) (json.RawMessage, error) {
	payload := map[string]any{
		"comment_source": 601,
		"server_channel": 1000,
		"group_id":       videoID,
		"group_type":     30,
		"comment_type":   20,
		"sort":           1,
		"business_param": map[string]any{
			"book_id":               seriesID,
			"start_offset_time":     startMs,
			"playlet_item_duration": durationMs,
		},
		"count":             90,
		"cursor":            cursor,
		"aid":               8662,
		"compliance_status": 0,
	}
	bodyBytes, _ := json.Marshal(payload)

	var lastErr error
	for _, origin := range DefaultUpstreamOrigins {
		if ctx.Err() != nil {
			return nil, &UpstreamError{Code: "CANCELLED", Message: "cancelled", Err: ctx.Err()}
		}
		if !time.Now().Before(deadline) {
			break
		}
		endpoint := origin + "/novel/commentapi/comment/list/" + videoID + "/v1/"
		signed, err := signer.BuildSignedRequest(prof, bodyBytes, endpoint, nil, dev, time.Now())
		if err != nil {
			return nil, err
		}
		signed.Headers["lc"] = "101"

		perReqDeadline := time.Now().Add(5 * time.Second)
		if deadline.Before(perReqDeadline) {
			perReqDeadline = deadline
		}
		text, err := c.http.DoText(ctx, "POST", signed.URL, signed.Headers, signed.Body, perReqDeadline)
		if err != nil {
			lastErr = err
			if !IsRecoverableModelError(err) || ctx.Err() != nil {
				c.recordFailure()
				return nil, err
			}
			continue
		}
		c.recordSuccess()
		return json.RawMessage(text), nil
	}

	c.recordFailure()
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &UpstreamError{Code: "ETIMEDOUT", Message: "danmaku request timed out"}
}

// HeadMedia delegates HEAD probe to the underlying HTTP client.
func (c *HongguoClient) HeadMedia(ctx context.Context, mediaURL string, headers map[string]string, timeout time.Duration) (int, string, int64, error) {
	return c.http.HeadMedia(ctx, mediaURL, headers, timeout)
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
