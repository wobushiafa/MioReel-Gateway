package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	gateway "mioreel-gateway/server"
	"mioreel-gateway/server/internal/device"
	"mioreel-gateway/server/internal/profile"
	"mioreel-gateway/server/internal/resolver"
	"mioreel-gateway/server/internal/signer"
	"mioreel-gateway/server/internal/upstream"
)

type searchCursor struct {
	TabType  int
	Offset   int
	Passback string
	SearchID string
}

type searchState struct {
	pages   map[int]gateway.SearchData
	cursors map[int]searchCursor
	endPage int
	updated time.Time
}

// SearchService implements GET /api/v1/search?q=.
type SearchService struct {
	profiles *profile.Manager
	devices  *device.Manager
	upstream *upstream.HongguoClient

	mu     sync.Mutex
	states map[string]*searchState
}

func NewSearchService(profiles *profile.Manager, devices *device.Manager, up *upstream.HongguoClient) *SearchService {
	return &SearchService{
		profiles: profiles,
		devices:  devices,
		upstream: up,
		states:   make(map[string]*searchState),
	}
}

func (s *SearchService) Search(ctx context.Context, rawQuery string, page int) (gateway.SearchData, error) {
	query := strings.TrimSpace(rawQuery)
	if len(query) > 100 {
		query = string([]rune(query)[:100])
	}
	if page < 1 {
		page = 1
	}
	if query == "" {
		return gateway.SearchData{
			Query:   "",
			Page:    page,
			HasMore: false,
			Total:   0,
			List:    []gateway.SeriesSummary{},
		}, nil
	}

	s.mu.Lock()
	st := s.states[query]
	if page == 1 || st == nil || time.Since(st.updated) > 15*time.Minute {
		st = &searchState{
			pages:   make(map[int]gateway.SearchData),
			cursors: map[int]searchCursor{1: {}},
			updated: time.Now(),
		}
		s.states[query] = st
	}
	if st.endPage > 0 && page > st.endPage {
		s.mu.Unlock()
		return gateway.SearchData{Query: query, Page: page, HasMore: false, Total: 0, List: []gateway.SeriesSummary{}}, nil
	}
	if cached, ok := st.pages[page]; ok {
		s.mu.Unlock()
		return cached, nil
	}
	cur, hasCur := st.cursors[page]
	s.mu.Unlock()

	if !hasCur {
		return gateway.SearchData{}, NewBadRequest("搜索游标已过期，请从第 1 页重新搜索")
	}

	deadline := time.Now().Add(20 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	dev, err := s.devices.Get(ctx, deadline)
	if err != nil {
		return gateway.SearchData{}, MapError(err)
	}

	var (
		res     []gateway.SeriesSummary
		nextCur searchCursor
		hasMore bool
	)

	if page == 1 && cur.Offset == 0 && cur.TabType == 0 {
		res, nextCur, hasMore, err = s.fetchInitialMerged(ctx, dev, query, deadline)
	} else {
		if cur.TabType == 0 {
			cur.TabType = 29
		}
		res, nextCur, hasMore, err = s.fetchPage(ctx, dev, query, cur, deadline)
	}
	if err != nil {
		return gateway.SearchData{}, MapError(err)
	}

	out := gateway.SearchData{
		Query:   query,
		Page:    page,
		HasMore: hasMore,
		Total:   len(res),
		List:    res,
	}

	s.mu.Lock()
	st.pages[page] = out
	if hasMore {
		st.cursors[page+1] = nextCur
	} else {
		st.endPage = page
	}
	st.updated = time.Now()
	s.mu.Unlock()

	return out, nil
}

type rawSearchCell struct {
	VideoData []struct {
		SeriesID      string           `json:"series_id"`
		Title         string           `json:"title"`
		Cover         string           `json:"cover"`
		VideoDesc     string           `json:"video_desc"`
		EpisodeCnt    resolver.FlexInt `json:"episode_cnt"`
		ContentType   resolver.FlexInt `json:"content_type"`
		SubscribeItem json.RawMessage  `json:"subscribe_item"`
		VideoDetail   *struct {
			SeriesID    string           `json:"series_id"`
			SeriesIDStr string           `json:"series_id_str"`
			SeriesTitle string           `json:"series_title"`
			SeriesCover string           `json:"series_cover"`
			SeriesIntro string           `json:"series_intro"`
			EpisodeCnt  resolver.FlexInt `json:"episode_cnt"`
			ContentType resolver.FlexInt `json:"content_type"`
		} `json:"video_detail"`
	} `json:"video_data"`
	LynxData string `json:"lynx_data"`
}

type rawSearchTab struct {
	TabType     resolver.FlexInt `json:"tab_type"`
	Title       string           `json:"title"`
	NextOffset  resolver.FlexInt `json:"next_offset"`
	HasMore     bool             `json:"has_more"`
	Passback    string           `json:"passback"`
	SearchID    string           `json:"search_id"`
	Data        []rawSearchCell  `json:"data"`
	SectionData []struct {
		CellDatas []rawSearchCell `json:"cell_datas"`
	} `json:"section_data"`
}

type rawSearchEnvelope struct {
	SearchTabs []rawSearchTab `json:"search_tabs"`
}

func (s *SearchService) fetchSearchEnvelope(ctx context.Context, dev signer.Device, query string, cur searchCursor, deadline time.Time) (*rawSearchEnvelope, error) {
	tabType := cur.TabType
	if tabType != 11 && tabType != 29 {
		tabType = 11
	}
	firstEnter := "false"
	if cur.Offset == 0 {
		firstEnter = "true"
	}
	params := []signer.QueryKV{
		{Key: "query", Value: query},
		{Key: "count", Value: "10"},
		{Key: "offset", Value: strconv.Itoa(cur.Offset)},
		{Key: "tab_type", Value: strconv.Itoa(tabType)},
		{Key: "tab_name", Value: "video"},
		{Key: "search_source", Value: "1"},
		{Key: "use_correct", Value: "true"},
		{Key: "use_lynx", Value: "false"},
		{Key: "user_is_login", Value: "0"},
		{Key: "bookshelf_search_plan", Value: "4"},
		{Key: "bookstore_tab", Value: "16"},
		{Key: "is_first_enter_search", Value: firstEnter},
	}
	if cur.Passback != "" {
		params = append(params, signer.QueryKV{Key: "passback", Value: cur.Passback})
	}
	if cur.SearchID != "" {
		params = append(params, signer.QueryKV{Key: "search_id", Value: cur.SearchID})
	}

	raw, err := s.upstream.FetchSearchRaw(ctx, s.profiles.Current(), dev, params, deadline)
	if err != nil {
		return nil, err
	}
	var parsed rawSearchEnvelope
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &upstream.UpstreamError{Code: "INVALID_RESPONSE", Message: "search parse failed", Err: err}
	}
	return &parsed, nil
}

func pickSearchTab(env *rawSearchEnvelope, wantType int) *rawSearchTab {
	if env == nil {
		return nil
	}
	for i := range env.SearchTabs {
		if int(env.SearchTabs[i].TabType) == wantType {
			return &env.SearchTabs[i]
		}
	}
	for i := range env.SearchTabs {
		title := strings.TrimSpace(env.SearchTabs[i].Title)
		if wantType == 11 && title == "综合" {
			return &env.SearchTabs[i]
		}
		if wantType == 29 && (title == "剧集" || title == "短剧") {
			return &env.SearchTabs[i]
		}
	}
	return nil
}

func (s *SearchService) fetchInitialMerged(ctx context.Context, dev signer.Device, query string, deadline time.Time) ([]gateway.SeriesSummary, searchCursor, bool, error) {
	var (
		env11, env29 *rawSearchEnvelope
		err11, err29 error
		wg           sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		env11, err11 = s.fetchSearchEnvelope(ctx, dev, query, searchCursor{TabType: 11}, deadline)
	}()
	go func() {
		defer wg.Done()
		env29, err29 = s.fetchSearchEnvelope(ctx, dev, query, searchCursor{TabType: 29}, deadline)
	}()
	wg.Wait()

	if env11 == nil && env29 == nil {
		if err11 != nil {
			return nil, searchCursor{}, false, err11
		}
		return nil, searchCursor{}, false, err29
	}

	tab11 := pickSearchTab(env11, 11)
	if tab11 == nil {
		tab11 = pickSearchTab(env29, 11)
	}
	tab29 := pickSearchTab(env29, 29)
	if tab29 == nil {
		tab29 = pickSearchTab(env11, 29)
	}

	var list11, list29 []gateway.SeriesSummary
	var cur11, cur29 searchCursor
	var more11, more29 bool
	if tab11 != nil {
		list11 = extractSearchItems(*tab11)
		nextOff := int(tab11.NextOffset)
		more11 = tab11.HasMore && nextOff > 0
		cur11 = searchCursor{TabType: 11, Offset: nextOff, Passback: tab11.Passback, SearchID: tab11.SearchID}
	}
	if tab29 != nil {
		list29 = extractSearchItems(*tab29)
		nextOff := int(tab29.NextOffset)
		more29 = tab29.HasMore && nextOff > 0
		cur29 = searchCursor{TabType: 29, Offset: nextOff, Passback: tab29.Passback, SearchID: tab29.SearchID}
	}

	seen := make(map[string]struct{}, len(list11)+len(list29))
	merged := make([]gateway.SeriesSummary, 0, len(list11)+len(list29))
	for _, item := range append(list11, list29...) {
		if _, dup := seen[item.SeriesID]; dup {
			continue
		}
		seen[item.SeriesID] = struct{}{}
		merged = append(merged, item)
	}

	if more29 {
		return merged, cur29, true, nil
	}
	if more11 {
		return merged, cur11, true, nil
	}
	if tab29 != nil {
		return merged, cur29, false, nil
	}
	return merged, cur11, false, nil
}

func (s *SearchService) fetchPage(ctx context.Context, dev signer.Device, query string, cur searchCursor, deadline time.Time) ([]gateway.SeriesSummary, searchCursor, bool, error) {
	parsed, err := s.fetchSearchEnvelope(ctx, dev, query, cur, deadline)
	if err != nil {
		return nil, searchCursor{}, false, err
	}

	chosen := pickSearchTab(parsed, cur.TabType)
	if chosen == nil && cur.TabType == 11 {
		for i := range parsed.SearchTabs {
			if len(extractSearchItems(parsed.SearchTabs[i])) > 0 {
				chosen = &parsed.SearchTabs[i]
				break
			}
		}
	}
	if chosen == nil && len(parsed.SearchTabs) > 0 {
		chosen = &parsed.SearchTabs[0]
	}
	if chosen == nil {
		return []gateway.SeriesSummary{}, searchCursor{}, false, nil
	}

	list := extractSearchItems(*chosen)
	nextOff := int(chosen.NextOffset)
	hasMore := chosen.HasMore && nextOff > cur.Offset
	chosenType := int(chosen.TabType)
	if chosenType == 0 {
		chosenType = cur.TabType
	}
	nextCur := searchCursor{
		TabType:  chosenType,
		Offset:   nextOff,
		Passback: chosen.Passback,
		SearchID: chosen.SearchID,
	}
	return list, nextCur, hasMore, nil
}

func extractSearchItems(tab rawSearchTab) []gateway.SeriesSummary {
	var out []gateway.SeriesSummary
	seen := make(map[string]struct{})

	var collectCell func(cell rawSearchCell, depth int)
	collectCell = func(cell rawSearchCell, depth int) {
		for _, vd := range cell.VideoData {
			var id, title, cover, intro string
			var epCnt, ct int
			if vd.VideoDetail != nil {
				id = firstNonEmpty(vd.VideoDetail.SeriesIDStr, vd.SeriesID, vd.VideoDetail.SeriesID)
				title = cleanText(firstNonEmpty(vd.VideoDetail.SeriesTitle, vd.Title))
				cover = cleanCoverURL(firstNonEmpty(vd.VideoDetail.SeriesCover, vd.Cover))
				intro = cleanText(firstNonEmpty(vd.VideoDetail.SeriesIntro, vd.VideoDesc))
				epCnt = int(vd.VideoDetail.EpisodeCnt)
				ct = int(vd.VideoDetail.ContentType)
			} else {
				id = vd.SeriesID
				title = cleanText(vd.Title)
				cover = cleanCoverURL(vd.Cover)
				intro = cleanText(vd.VideoDesc)
				epCnt = int(vd.EpisodeCnt)
				ct = int(vd.ContentType)
			}
			if epCnt <= 0 {
				epCnt = int(vd.EpisodeCnt)
			}
			if ct <= 0 {
				ct = int(vd.ContentType)
			}
			hasSubscribe := len(vd.SubscribeItem) > 0 && string(vd.SubscribeItem) != "null"
			if (ct == 1001 || ct == 1003) && epCnt <= 0 && !hasSubscribe {
				continue
			}
			if !isValidID(id) || title == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			remark := ""
			if epCnt > 0 {
				remark = fmt.Sprintf("全%d集", epCnt)
			}
			out = append(out, gateway.SeriesSummary{
				SeriesID:     id,
				Title:        title,
				Cover:        cover,
				EpisodeCount: epCnt,
				Remark:       remark,
				Intro:        intro,
				Tags:         []string{},
			})
		}

		if depth < 2 {
			trimmed := strings.TrimSpace(cell.LynxData)
			if strings.HasPrefix(trimmed, "{") {
				var ld struct {
					CellData []rawSearchCell `json:"cell_data"`
				}
				if json.Unmarshal([]byte(upstream.QuoteLongJSONIDs(trimmed)), &ld) == nil {
					for _, child := range ld.CellData {
						collectCell(child, depth+1)
					}
				}
			}
		}
	}

	for _, cell := range tab.Data {
		collectCell(cell, 0)
	}
	for _, sec := range tab.SectionData {
		for _, cell := range sec.CellDatas {
			collectCell(cell, 0)
		}
	}

	if out == nil {
		out = []gateway.SeriesSummary{}
	}
	return out
}
