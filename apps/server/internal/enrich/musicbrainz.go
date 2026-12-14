package enrich

// MusicBrainz + Cover Art Archive（LIB-06 / LIB-10 音乐侧）。
// 速率限制：官方要求 1 req/s 且必须带可识别 User-Agent（由 Engine.rateLimit 保证）。

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

type MusicBrainz struct{ eng *Engine }

func (m *MusicBrainz) Name() string { return "musicbrainz" }

type mbRelease struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Score        int    `json:"score"`
	Date         string `json:"date"`
	Country      string `json:"country"`
	ArtistCredit []struct {
		Name string `json:"name"`
	} `json:"artist-credit"`
	LabelInfo []struct {
		Label struct {
			Name string `json:"name"`
		} `json:"label"`
	} `json:"label-info"`
	Genres []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Media []struct {
		Tracks []struct {
			Title  string `json:"title"`
			Length int    `json:"length"` // ms
		} `json:"tracks"`
	} `json:"media"`
}

type mbSearchResp struct {
	Releases []mbRelease `json:"releases"`
}

func (m *MusicBrainz) MatchCollection(ctx context.Context, t *Target) (*Match, error) {
	// 组合查询：用主标题（去括号别名），否则 MusicBrainz 精确匹配会返回 0
	// 如 "11月的蕭邦 (November's Chopin)" 应查 "11月的蕭邦"
	title := mainTitle(t.Title)
	q := fmt.Sprintf(`release:"%s"`, title)
	if t.Artist != "" {
		q += fmt.Sprintf(` AND artist:"%s"`, t.Artist)
	}
	u := "https://musicbrainz.org/ws/2/release/?query=" + url.QueryEscape(q) + "&fmt=json&limit=5"
	var resp mbSearchResp
	if err := m.eng.getJSON(ctx, "musicbrainz", u, &resp); err != nil {
		return nil, err
	}
	if len(resp.Releases) == 0 && t.Artist != "" {
		// 回退：仅按标题查（艺术家名繁简/译名差异时常见）
		u = "https://musicbrainz.org/ws/2/release/?query=" + url.QueryEscape(fmt.Sprintf(`release:"%s"`, title)) + "&fmt=json&limit=5"
		resp = mbSearchResp{}
		if err := m.eng.getJSON(ctx, "musicbrainz", u, &resp); err != nil {
			return nil, err
		}
	}
	if len(resp.Releases) == 0 {
		return nil, nil
	}

	// 选最佳：标题 + 艺术家 + 曲目数匹配度
	var best *mbRelease
	bestScore := 0.0
	for i := range resp.Releases {
		r := &resp.Releases[i]
		artistName := ""
		if len(r.ArtistCredit) > 0 {
			artistName = r.ArtistCredit[0].Name
		}
		s := scoreMatch(t.Title, r.Title) * 0.6
		if t.Artist != "" {
			s += scoreMatch(t.Artist, artistName) * 0.4
		} else {
			s += 0.2
		}
		// 曲目数吻合加分
		if len(t.Tracks) > 0 && len(r.Media) > 0 && len(r.Media[0].Tracks) == len(t.Tracks) {
			s += 0.1
		}
		if s > bestScore {
			bestScore, best = s, r
		}
	}
	if best == nil {
		return nil, nil
	}

	out := &Match{
		Provider:   "musicbrainz",
		Confidence: bestScore,
		Title:      best.Title,
		Year:       parseYear(best.Date),
		MBID:       best.ID,
	}
	if len(best.ArtistCredit) > 0 {
		out.Artist = best.ArtistCredit[0].Name
	}
	for _, g := range best.Genres {
		out.Genres = append(out.Genres, g.Name)
	}
	if len(out.Genres) == 0 {
		for _, g := range best.Tags {
			out.Genres = append(out.Genres, g.Name)
		}
	}
	if len(best.LabelInfo) > 0 {
		out.Publisher = best.LabelInfo[0].Label.Name
	}
	for _, md := range best.Media {
		for _, tr := range md.Tracks {
			out.TrackTitles = append(out.TrackTitles, tr.Title)
		}
	}
	// Cover Art Archive：release 存在封面即返回 front 图 URL
	out.CoverURL = fmt.Sprintf("https://coverartarchive.org/release/%s/front-500", best.ID)
	return out, nil
}

func parseYear(date string) int {
	if len(date) >= 4 {
		n := 0
		for i := 0; i < 4; i++ {
			c := date[i]
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	return 0
}

// mainTitle 去掉括号内的英文别名，返回主标题（用于 MusicBrainz 精确查询）。
func mainTitle(s string) string {
	if i := strings.IndexAny(s, "(（"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

var _ = strings.TrimSpace
