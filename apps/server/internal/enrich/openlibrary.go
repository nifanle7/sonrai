package enrich

// OpenLibrary（ABD-14 有声书/图书侧）：按 ISBN 或 标题+作者 匹配封面、简介、出版信息。
// 无 ISBN 时用 search.json 模糊匹配，要求较高置信度才采纳。

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

type OpenLibrary struct{ eng *Engine }

func (o *OpenLibrary) Name() string { return "openlibrary" }

type olDoc struct {
	Key           string   `json:"key"`
	Title         string   `json:"title"`
	Author        []string `json:"author_name"`
	FirstPub      int      `json:"first_publish_year"`
	Publisher     []string `json:"publisher"`
	Subject       []string `json:"subject"`
	ISBN          []string `json:"isbn"`
	CoverI        int      `json:"cover_i"`
	FirstSentence []string `json:"first_sentence"`
}

type olResp struct {
	Docs []olDoc `json:"docs"`
}

func (o *OpenLibrary) MatchCollection(ctx context.Context, t *Target) (*Match, error) {
	// 1) 有 ISBN → 精确查询
	if t.ISBN != "" {
		u := "https://openlibrary.org/api/books?bibkeys=ISBN:" + url.QueryEscape(t.ISBN) + "&format=json&jscmd=data"
		var raw map[string]struct {
			Title   string `json:"title"`
			Authors []struct {
				Name string `json:"name"`
			} `json:"authors"`
			Publishers []struct {
				Name string `json:"name"`
			} `json:"publishers"`
			PublishDate string `json:"publish_date"`
			Cover       struct {
				Large  string `json:"large"`
				Medium string `json:"medium"`
			} `json:"cover"`
			Subjects []struct {
				Name string `json:"name"`
			} `json:"subjects"`
		}
		if err := o.eng.getJSON(ctx, "openlibrary", u, &raw); err == nil {
			for _, b := range raw {
				m := &Match{Provider: "openlibrary", Confidence: 0.95, Title: b.Title, Year: parseYear(b.PublishDate), ISBN: t.ISBN}
				if len(b.Authors) > 0 {
					m.Artist = b.Authors[0].Name
				}
				if len(b.Publishers) > 0 {
					m.Publisher = b.Publishers[0].Name
				}
				for _, s := range b.Subjects {
					m.Genres = append(m.Genres, s.Name)
				}
				if b.Cover.Large != "" {
					m.CoverURL = b.Cover.Large
				} else if b.Cover.Medium != "" {
					m.CoverURL = b.Cover.Medium
				}
				if m.Title != "" {
					return m, nil
				}
			}
		}
	}

	// 2) 标题 + 作者 模糊搜索
	q := t.Title
	if t.Artist != "" {
		q += " " + t.Artist
	}
	u := "https://openlibrary.org/search.json?q=" + url.QueryEscape(q) + "&limit=5&fields=key,title,author_name,first_publish_year,publisher,subject,isbn,cover_i"
	var resp olResp
	if err := o.eng.getJSON(ctx, "openlibrary", u, &resp); err != nil {
		return nil, err
	}
	var best *olDoc
	bestScore := 0.0
	for i := range resp.Docs {
		d := &resp.Docs[i]
		s := scoreMatch(t.Title, d.Title) * 0.7
		if t.Artist != "" && len(d.Author) > 0 {
			s += scoreMatch(t.Artist, strings.Join(d.Author, " ")) * 0.3
		} else {
			s += 0.1
		}
		if s > bestScore {
			bestScore, best = s, d
		}
	}
	if best == nil || bestScore < 0.6 {
		return nil, nil
	}

	m := &Match{
		Provider:   "openlibrary",
		Confidence: bestScore,
		Title:      best.Title,
		Year:       best.FirstPub,
		MBID:       best.Key,
	}
	if len(best.Author) > 0 {
		m.Artist = best.Author[0]
	}
	if len(best.Publisher) > 0 {
		m.Publisher = best.Publisher[0]
	}
	for i, s := range best.Subject {
		if i >= 5 {
			break
		}
		m.Genres = append(m.Genres, s)
	}
	if len(best.ISBN) > 0 {
		m.ISBN = best.ISBN[0]
	}
	if len(best.FirstSentence) > 0 {
		m.Synopsis = best.FirstSentence[0]
	}
	if best.CoverI > 0 {
		m.CoverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", best.CoverI)
	}
	return m, nil
}
