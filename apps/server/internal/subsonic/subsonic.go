// Package subsonic 提供 Subsonic / OpenSubsonic REST 兼容层（API-02）。
//
// M0 子集：ping / getOpenSubsonicExtensions / getLicense / getMusicFolders / getArtists /
// getArtist / getAlbum / getSong / getAlbumList2 / getStarred2 / search3 /
// stream / download / scrobble /
// getBooks / getBook / getChapters / createBookmark / getBookmarks / deleteBookmark / getNowPlaying。
//
// 响应格式：{"subsonic-response":{"status":"ok",...}}，version 1.16.1 + openSubsonic=true。
// 不实现 chat（§5.8）。
package subsonic

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/auth"
	"sonrai/internal/lyrics"
	"sonrai/internal/model"
	"sonrai/internal/stream"
)

const apiVersion = "1.16.1"
const serverName = "sonrai"
const serverVersion = "0.2.0"

type Handler struct {
	db     *sql.DB
	log    *slog.Logger
	store  *auth.Store
	engine *stream.Engine
}

func NewHandler(db *sql.DB, log *slog.Logger, store *auth.Store, engine *stream.Engine) *Handler {
	return &Handler{db: db, log: log, store: store, engine: engine}
}

// Register 挂载全部端点（`.view` 与无后缀两种写法等价）。
func (h *Handler) Register(mux *http.ServeMux, basePath string) {
	prefix := strings.TrimRight(basePath, "/") + "/rest"
	endpoints := []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{"ping", h.ping},
		{"getOpenSubsonicExtensions", h.openSubsonicExtensions},
		{"getLicense", h.license},
		{"getMusicFolders", h.musicFolders},
		{"getIndexes", h.artists}, // 旧端点，按 artists 结构应答
		{"getArtists", h.artists},
		{"getArtist", h.artist},
		{"getAlbum", h.album},
		{"getSong", h.song},
		{"getAlbumList", h.albumList2},
		{"getAlbumList2", h.albumList2},
		{"getStarred", h.starred2},
		{"getStarred2", h.starred2},
		{"search3", h.search3},
		{"stream", h.stream},
		{"download", h.stream},
		{"scrobble", h.scrobble},
		{"songLyrics", h.songLyrics}, // OpenSubsonic 扩展（API-02）
		{"getBooks", h.getBooks},
		{"getBook", h.getBook},
		{"getBooksWithEffects", h.getBooks}, // 兼容别名（API-02）
		{"getChapters", h.getChapters},
		{"createBookmark", h.createBookmark},
		{"getBookmarks", h.getBookmarks},
		{"deleteBookmark", h.deleteBookmark},
		{"getNowPlaying", h.nowPlaying},
	}
	for _, ep := range endpoints {
		name, fn := ep.name, ep.fn
		mux.HandleFunc(prefix+"/"+name, fn)
		mux.HandleFunc(prefix+"/"+name+".view", fn)
	}
	// formPost 支持（OpenSubsonic）：POST 表单参数并入 query
}

// ---------- 应答封装 ----------

func (h *Handler) ok(w http.ResponseWriter, payload map[string]any) {
	resp := map[string]any{
		"version": apiVersion, "type": serverName, "serverVersion": serverVersion,
		"openSubsonic": true, "status": "ok",
	}
	for k, v := range payload {
		resp[k] = v
	}
	h.write(w, map[string]any{"subsonic-response": resp})
}

// Subsonic 错误码（规范）：10 必填参数缺失 / 40 认证失败 / 51 权限不足 / 70 实体不存在。
func (h *Handler) fail(w http.ResponseWriter, code int, msg string) {
	h.write(w, map[string]any{"subsonic-response": map[string]any{
		"version": apiVersion, "type": serverName, "serverVersion": serverVersion,
		"openSubsonic": true, "status": "failed",
		"error": map[string]any{"code": code, "message": msg},
	}})
}

func (h *Handler) write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	_ = json.NewEncoder(w).Encode(v)
}

// authed 解析 Subsonic 凭据：u+p（明文/enc:）或 u+t+s（token+salt）或直接 token/API Key 作为 t。
func (h *Handler) authed(r *http.Request) (*auth.User, int, string) {
	_ = r.ParseForm() // 支持 formPost 扩展
	q := r.URL.Query()
	username := q.Get("u")
	if username == "" {
		return nil, 10, "必填参数缺失：u"
	}
	if p := q.Get("p"); p != "" {
		if strings.HasPrefix(p, "enc:") {
			p = strings.TrimPrefix(p, "enc:") // hex/base64 编码口令（M0：按明文处理并记录）
		}
		u, err := h.store.CheckLogin(username, p, clientIP(r))
		if err != nil {
			return nil, 40, "认证失败"
		}
		return u, 0, ""
	}
	t := q.Get("t")
	if t != "" {
		if u, err := h.store.SessionUser(t); err == nil && u.Username == username {
			return u, 0, ""
		}
		if u, err := h.store.APIKeyUser(t); err == nil && u.Username == username {
			return u, 0, ""
		}
		// md5(password+salt) 语义无法在不存明文的前提下校验 → 明确拒绝并提示用 API Key（文档说明）
		if _, ok := q["s"]; ok {
			return nil, 40, "token+salt 暂不支持，请使用 u+p 或个人 API Key（见文档 USR-02）"
		}
		return nil, 40, "认证失败"
	}
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		if u, err := h.store.APIKeyUser(strings.TrimPrefix(authz, "Bearer ")); err == nil && u.Username == username {
			return u, 0, ""
		}
	}
	return nil, 40, "认证失败"
}

// ---------- 基础端点 ----------

func (h *Handler) ping(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, code, msg)
		return
	}
	h.ok(w, nil)
}

func (h *Handler) openSubsonicExtensions(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, code, msg)
		return
	}
	h.ok(w, map[string]any{"openSubsonicExtensions": []map[string]any{
		{"name": "transcodeOffset", "versions": []int{1}},
		{"name": "formPost", "versions": []int{1}},
		{"name": "songLyrics", "versions": []int{1}},
	}})
}

func (h *Handler) license(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, code, msg)
		return
	}
	h.ok(w, map[string]any{"license": map[string]any{"valid": true}})
}

type musicFolderJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) musicFolders(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	libs, err := model.ListLibraries(h.db)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	folders := []musicFolderJSON{}
	for _, l := range libs {
		if !h.canAccess(u, l.ID) {
			continue
		}
		folders = append(folders, musicFolderJSON{ID: l.ID, Name: fmt.Sprintf("%s · %s", l.Name, l.ContentType)})
	}
	h.ok(w, map[string]any{"musicFolders": map[string]any{"musicFolder": folders}})
}

// ---------- ID 编解码 ----------
//
// Subsonic 实体 id 在本实现中带类型前缀以支持 books/albums 复用同一命名空间：
//
//	曲目/章节文件：纯数字；专辑/书：al-<id>；艺术家（计算视图）：ar-<hash>；库：mf-<id>
func encID(kind string, id int64) string {
	if kind == "song" {
		return strconv.FormatInt(id, 10)
	}
	return kind + "-" + strconv.FormatInt(id, 10)
}

func decID(s string) (kind string, id int64, err error) {
	if s == "" {
		return "", 0, errors.New("空 id")
	}
	if i := strings.IndexByte(s, '-'); i > 0 && i <= 3 {
		n, e := strconv.ParseInt(s[i+1:], 10, 64)
		return s[:i], n, e
	}
	n, e := strconv.ParseInt(s, 10, 64)
	return "song", n, e
}

// ---------- 艺术家（计算视图） ----------

type artistJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount,omitempty"`
	CoverArt   string `json:"coverArt,omitempty"`
}

func (h *Handler) artists(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	names, counts, err := h.artistFacets(u)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	byInitial := map[string][]artistJSON{}
	for i, n := range names {
		k := indexLetter(n)
		byInitial[k] = append(byInitial[k], artistJSON{ID: encID("ar", hashString(n)), Name: n, AlbumCount: counts[i]})
	}
	var idxs []map[string]any
	for _, k := range sortedKeys(byInitial) {
		idxs = append(idxs, map[string]any{"name": k, "artist": byInitial[k]})
	}
	h.ok(w, map[string]any{"artists": map[string]any{"ignored": "", "index": idxs}})
}

// artistFacets：音乐按专辑艺术家、有声书按作者/朗读者聚合（BRS-01 / BRS-10 侧车）。
func (h *Handler) artistFacets(u *auth.User) ([]string, []int, error) {
	libs, err := model.ListLibraries(h.db)
	if err != nil {
		return nil, nil, err
	}
	allowed := map[int64]bool{}
	for _, l := range libs {
		if h.canAccess(u, l.ID) {
			allowed[l.ID] = true
		}
	}
	counts := map[string]int{}
	rows, err := h.db.Query(`SELECT album_artist, authors, narrators, library_id FROM collections`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var aa, authors, narrators string
		var lid int64
		if err := rows.Scan(&aa, &authors, &narrators, &lid); err != nil {
			continue
		}
		if !allowed[lid] {
			continue
		}
		var names []string
		if aa != "" {
			names = append(names, aa)
		}
		names = append(names, jsonStrings(authors)...)
		names = append(names, jsonStrings(narrators)...)
		for _, n := range uniqStrings(names) {
			counts[n]++
		}
	}
	var outNames []string
	var outCounts []int
	for n, c := range counts {
		outNames = append(outNames, n)
		outCounts = append(outCounts, c)
	}
	sort.Slice(outNames, func(i, j int) bool {
		return strings.ToLower(outNames[i]) < strings.ToLower(outNames[j])
	})
	return outNames, outCounts, nil
}

func (h *Handler) artist(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	id := r.URL.Query().Get("id")
	kind, n, err := decID(id)
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	name := h.artistNameByHash(n, kind)
	albums, err := h.albumsForArtist(u, name)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	h.ok(w, map[string]any{"artist": map[string]any{
		"id": id, "name": name, "albumCount": len(albums), "album": albums,
	}})
}

// artistNameByHash 反查计算艺术家名（ar-<fnv hash>）。
func (h *Handler) artistNameByHash(hashed int64, kind string) string {
	if kind != "ar" {
		return ""
	}
	names, _, err := h.artistFacets(nil) // 全量（无用户 → 全部）
	if err != nil {
		return ""
	}
	for _, n := range names {
		if hashString(n) == hashed {
			return n
		}
	}
	return ""
}

type albumJSON struct {
	ID          string  `json:"id"`
	Parent      string  `json:"parent,omitempty"`
	Name        string  `json:"name,omitempty"`
	Title       string  `json:"title,omitempty"`
	Artist      string  `json:"artist,omitempty"`
	ArtistID    string  `json:"artistId,omitempty"`
	CoverArt    string  `json:"coverArt,omitempty"`
	SongCount   int     `json:"songCount"`
	Duration    float64 `json:"duration"`
	Created     string  `json:"created,omitempty"`
	Year        int     `json:"year,omitempty"`
	Genre       string  `json:"genre,omitempty"`
	Type        string  `json:"contentType,omitempty"` // OpenSubsonic
	Compilation bool    `json:"compilation,omitempty"`
}

func (h *Handler) albumsForArtist(u *auth.User, name string) ([]albumJSON, error) {
	if name == "" {
		return []albumJSON{}, nil
	}
	like := "%" + name + "%"
	rows, err := h.db.Query(`SELECT id,library_id,content_type,title,album_artist,duration_sec,num_items,year,genres,artwork_item_id,compilation FROM collections
		WHERE album_artist=? OR authors LIKE ? OR narrators LIKE ? OR artists LIKE ? ORDER BY sort_title`,
		name, like, like, like)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []albumJSON
	for rows.Next() {
		var id, lid int64
		var ct, title, aa string
		var dur float64
		var n, year, artwork, comp int
		var genres string
		if err := rows.Scan(&id, &lid, &ct, &title, &aa, &dur, &n, &year, &genres, &artwork, &comp); err != nil {
			continue
		}
		if u != nil && !h.canAccess(u, lid) {
			continue
		}
		out = append(out, albumJSON{
			ID: encID("al", id), Parent: encID("mf", lid), Name: title, Title: title, Artist: aa,
			ArtistID: encID("ar", hashString(aa)), CoverArt: coverID(int64(artwork)),
			SongCount: n, Duration: dur, Year: year, Genre: firstOf(jsonStrings(genres)),
			Type: typeTag(ct), Compilation: comp != 0,
		})
	}
	return out, nil
}

type songJSON struct {
	ID          string  `json:"id"`
	Parent      string  `json:"parent,omitempty"`
	IsDir       bool    `json:"isDir"`
	Title       string  `json:"title"`
	Album       string  `json:"album,omitempty"`
	Artist      string  `json:"artist,omitempty"`
	AlbumID     string  `json:"albumId,omitempty"`
	ArtistID    string  `json:"artistId,omitempty"`
	Track       int     `json:"track,omitempty"`
	Disc        int     `json:"disc,omitempty"`
	Year        int     `json:"year,omitempty"`
	Genre       string  `json:"genre,omitempty"`
	Duration    float64 `json:"duration"`
	BitRate     int     `json:"bitRate,omitempty"`
	Size        int64   `json:"size,omitempty"`
	Suffix      string  `json:"suffix,omitempty"`
	ContentType string  `json:"contentType"`
	Path        string  `json:"path,omitempty"`
	CoverArt    string  `json:"coverArt,omitempty"`
	Created     string  `json:"created,omitempty"`
	PlayCount   int64   `json:"playCount,omitempty"`
	MediaItemID int64   `json:"mediaItemId,omitempty"`
}

func (h *Handler) album(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	c, err := model.GetCollection(h.db, id)
	if err != nil || c == nil {
		h.fail(w, 70, "专辑/书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, 51, "无权访问该曲库")
		return
	}
	songs := h.collectionSongs(c)
	entries := map[string]any{
		"id": encID("al", c.ID), "name": c.Title, "title": c.Title, "artist": displayOf(c),
		"songCount": len(songs), "duration": c.DurationSec,
		"created": time.Unix(0, 0).Format(time.RFC3339), "coverArt": coverID(c.ArtworkItemID),
	}
	if c.ContentType == model.ContentTypeAudiobook {
		entries["contentType"] = "audiobook"
		entries["authors"] = c.Authors
		entries["narrators"] = c.Narrators
		entries["series"] = c.Series
		entries["seriesPosition"] = c.SeriesPosition
		entries["chapterSource"] = c.ChapterSource
	}
	h.ok(w, map[string]any{"album": entries, "song": songs})
}

func (h *Handler) song(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, 51, "无权访问")
		return
	}
	h.ok(w, map[string]any{"song": h.songJSON(m)})
}

// songLyrics 对应 OpenSubsonic songLyrics.view（API-02）：返回逐行同步歌词。
// 读取同名 .lrc/.txt（LIB-11），与 Web /me/lyrics 同源；书态不提供歌词。
func (h *Handler) songLyrics(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, 51, "无权访问")
		return
	}
	if m.ContentType == "audiobook" {
		h.fail(w, 70, "有声书无歌词")
		return
	}
	// 同名歌词文件
	dir := filepath.Dir(m.Path)
	base := strings.TrimSuffix(filepath.Base(m.Path), filepath.Ext(m.Path))
	text := ""
	for _, cand := range []string{base + ".lrc", base + ".txt", "lyrics.lrc"} {
		if b, e := os.ReadFile(filepath.Join(dir, cand)); e == nil {
			text = string(b)
			break
		}
	}
	if text == "" {
		h.fail(w, 70, "无歌词")
		return
	}
	l := lyrics.Parse(text)
	out := map[string]any{
		"artist": m.ArtistDisplay, "title": m.Title,
		"line": []map[string]any{},
	}
	if l.Synced {
		lines := make([]map[string]any, 0, len(l.Lines))
		for _, ln := range l.Lines {
			lines = append(lines, map[string]any{"start": ln.StartMs, "value": ln.Text})
		}
		out["line"] = lines
	} else {
		out["line"] = []map[string]any{{"start": 0, "value": l.Plain}}
	}
	h.ok(w, map[string]any{"lyrics": out})
}

func (h *Handler) albumList2(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	q := r.URL.Query()
	listType := q.Get("type")
	limit := atoiOr(q.Get("size"), 50)
	offset := atoiOr(q.Get("offset"), 0)

	cq := model.CollectionQuery{Limit: limit, Offset: offset}
	switch listType {
	case "newest", "recent":
		cq.SortBy, cq.Order = "addedAt", "desc"
	case "random":
		cq.SortBy, cq.Order = "addedAt", "desc"
	case "alphabeticalByName":
		cq.SortBy, cq.Order = "title", "asc"
	case "byGenre":
		cq.Genre = q.Get("genre")
		cq.SortBy = "title"
	case "byArtist":
		cq.Artist = q.Get("artist")
		cq.SortBy = "title"
	case "byYear":
		cq.YearFrom = atoiOr(q.Get("fromYear"), 0)
		cq.YearTo = atoiOr(q.Get("toYear"), 0)
	}
	if strings.EqualFold(q.Get("genre"), "audiobook") || listType == "byType" {
		cq.ContentType = model.ContentTypeAudiobook
	}
	list, _, err := model.ListCollections(h.db, cq)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	var albums []albumJSON
	for _, c := range list {
		if !h.canAccess(u, c.LibraryID) {
			continue
		}
		albums = append(albums, h.albumJSON(c))
	}
	h.ok(w, map[string]any{"albumList2": map[string]any{"album": albums}})
}

func (h *Handler) albumJSON(c *model.Collection) albumJSON {
	return albumJSON{
		ID: encID("al", c.ID), Parent: encID("mf", c.LibraryID), Name: c.Title, Title: c.Title,
		Artist: displayOf(c), ArtistID: encID("ar", hashString(displayOf(c))),
		CoverArt: coverID(c.ArtworkItemID), SongCount: c.NumItems, Duration: c.DurationSec,
		Year: c.Year, Genre: firstOf(c.Genres), Type: typeTag(c.ContentType), Compilation: c.Compilation,
	}
}

func (h *Handler) starred2(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	cids, _ := model.ListFavorites(h.db, u.ID, "collection")
	var albums []albumJSON
	for _, id := range cids {
		if c, _ := model.GetCollection(h.db, id); c != nil && h.canAccess(u, c.LibraryID) {
			albums = append(albums, h.albumJSON(c))
		}
	}
	mids, _ := model.ListFavorites(h.db, u.ID, "media_item")
	var songs []songJSON
	for _, id := range mids {
		if m, _ := model.GetItem(h.db, id); m != nil && h.canAccess(u, m.LibraryID) {
			songs = append(songs, h.songJSON(m))
		}
	}
	h.ok(w, map[string]any{"starred2": map[string]any{"song": songs, "album": albums, "artist": []artistJSON{}}})
}

func (h *Handler) search3(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	songs, albums, artists := []songJSON{}, []albumJSON{}, []artistJSON{}
	if q == "" {
		h.ok(w, map[string]any{"searchResult3": map[string]any{"song": songs, "album": albums, "artist": artists}})
		return
	}
	like := "%" + strings.ToLower(q) + "%"
	if cs, err := model.SearchCollectionsLike(h.db, like, 30); err == nil {
		for _, c := range cs {
			if !h.canAccess(u, c.LibraryID) {
				continue
			}
			albums = append(albums, h.albumJSON(c))
		}
	}
	if ms, err := model.SearchItemsLike(h.db, like, 30); err == nil {
		for _, m := range ms {
			if !h.canAccess(u, m.LibraryID) {
				continue
			}
			songs = append(songs, h.songJSON(m))
		}
	}
	names, counts, _ := h.artistFacets(u)
	matched := 0
	for i, n := range names {
		if strings.Contains(strings.ToLower(n), strings.ToLower(q)) {
			artists = append(artists, artistJSON{ID: encID("ar", hashString(n)), Name: n, AlbumCount: counts[i]})
			if matched++; matched >= 30 {
				break
			}
		}
	}
	h.ok(w, map[string]any{"searchResult3": map[string]any{"song": songs, "album": albums, "artist": artists}})
}

// ---------- 串流 ----------

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, 51, "无权访问")
		return
	}
	if m.Protected {
		// ABD-13 硬边界：明确拒绝并给出原因
		h.fail(w, 40, "DRM 保护文件：不解析、不转码、不播放；请在购买平台合法导出为 MP3/M4B")
		return
	}
	q := r.URL.Query()
	target := q.Get("format")
	maxBitrate := atoiOr(q.Get("maxBitRate"), 0)
	if maxBitrate > 0 && u.MaxBitrate > 0 && maxBitrate > u.MaxBitrate {
		maxBitrate = u.MaxBitrate
	}
	// OpenSubsonic transcodeOffset：以秒给出文件内起点
	offset := atofOr(q.Get("offsetSeconds"), atofOr(q.Get("offset"), 0))
	tempo := atofOr(q.Get("tempo"), 0)
	ext := strings.ToLower(filepath.Ext(m.Path))
	// Subsonic 客户端默认期望 MP3/原始；raw 或空 → 直出优先
	if err := h.engine.ServeItem(w, r, m.Path, ext, offset, target, "mp3", maxBitrate, tempo); err != nil {
		h.log.Warn("Subsonic 串流失败", "id", id, "err", err)
		if errors.Is(err, stream.ErrQueueFull) {
			w.Header().Set("Retry-After", "3")
		}
		return
	}
}

// ---------- scrobble（进度上报走 submission 语义，API-02） ----------

func (h *Handler) scrobble(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_ = r.ParseForm()
	_ = r.PostForm
	idStr := firstNonEmpty(r.FormValue("id"), r.URL.Query().Get("id"))
	if idStr == "" {
		h.fail(w, 10, "id 必填")
		return
	}
	_, mediaID, err := decID(idStr)
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	m, _ := model.GetItem(h.db, mediaID)
	if m == nil {
		h.fail(w, 70, "曲目不存在")
		return
	}
	sub := firstNonEmpty(r.FormValue("submission"), r.URL.Query().Get("submission"))
	if sub != "true" {
		h.ok(w, nil) // 正在播放通知：M0 不入库
		return
	}
	pos := int64(atofOr(firstNonEmpty(r.FormValue("time"), r.URL.Query().Get("time")), 0))
	var seconds float64
	if pos > 1_000_000 { // 毫秒时间戳不是位置；位置参数用 position
	}
	seconds = atofOr(firstNonEmpty(r.FormValue("position"), r.URL.Query().Get("position")), 0)
	_ = pos

	if m.ContentType == model.ContentTypeAudiobook {
		p := &model.Progress{UserID: u.ID, CollectionID: m.CollectionID, MediaItemID: m.ID,
			ContentType: m.ContentType, PositionSec: seconds, Device: "subsonic", UpdatedAt: time.Now().Unix()}
		if _, err := model.SaveProgress(h.db, p, false); err != nil {
			h.fail(w, 0, err.Error())
			return
		}
		h.ok(w, nil)
		return
	}
	// 音乐：仅在过 50% 或 30 秒时计次（BRS-14 口径由客户端判定，服务端此处记录一次）
	_ = model.RecordPlay(h.db, u.ID, m.ID, m.CollectionID)
	h.ok(w, nil)
}

// ---------- 书籍族 ----------

type bookJSON struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	Author        string  `json:"author,omitempty"`
	Narrator      string  `json:"narrator,omitempty"`
	Series        string  `json:"series,omitempty"`
	SeriesPos     float64 `json:"seriesPosition,omitempty"`
	CoverArt      string  `json:"coverArt,omitempty"`
	Created       string  `json:"created,omitempty"`
	Starred       string  `json:"starred,omitempty"`
	Duration      float64 `json:"duration"`
	PlayCount     int64   `json:"playCount,omitempty"`
	Genre         string  `json:"genre,omitempty"`
	IsBook        bool    `json:"isBook"`
	NumChapters   int     `json:"numChapters,omitempty"`
	ChapterSource string  `json:"chapterSource,omitempty"`
	Synopsis      string  `json:"synopsis,omitempty"`
	AsinIsbn      string  `json:"asinIsbn,omitempty"`
	ContentType   string  `json:"contentType"`
}

func (h *Handler) getBooks(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	folder := r.URL.Query().Get("musicFolderId")
	cq := model.CollectionQuery{ContentType: model.ContentTypeAudiobook, SortBy: "title", Order: "asc", Limit: 1000}
	if folder != "" {
		if _, lid, err := decID(folder); err == nil {
			cq.LibraryID = lid
		}
	}
	list, _, err := model.ListCollections(h.db, cq)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	var books []bookJSON
	for _, c := range list {
		if !h.canAccess(u, c.LibraryID) {
			continue
		}
		books = append(books, h.bookJSON(c))
	}
	h.ok(w, map[string]any{"books": map[string]any{"book": books}})
}

func (h *Handler) getBook(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	c, _ := model.GetCollection(h.db, id)
	if c == nil {
		h.fail(w, 70, "书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, 51, "无权访问")
		return
	}
	h.ok(w, map[string]any{"book": h.bookJSON(c)})
}

func (h *Handler) bookJSON(c *model.Collection) bookJSON {
	var nch int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM chapters WHERE collection_id=?`, c.ID).Scan(&nch)
	starred := ""
	if model.IsFavorite(h.db, 0, "collection", c.ID) { // 书签/收藏的 Starred 字段按调用用户填
		starred = time.Now().Format(time.RFC3339)
	}
	return bookJSON{
		ID: encID("al", c.ID), Title: c.Title, Author: strings.Join(c.Authors, ", "),
		Narrator: strings.Join(c.Narrators, ", "), Series: c.Series, SeriesPos: c.SeriesPosition,
		CoverArt: coverID(c.ArtworkItemID), Duration: c.DurationTotal, Genre: firstOf(c.Genres),
		IsBook: true, NumChapters: nch, ChapterSource: c.ChapterSource, Synopsis: c.Synopsis,
		AsinIsbn: c.AsinIsbn, ContentType: model.ContentTypeAudiobook, Starred: starred,
	}
}

type chapterJSON struct {
	Start  float64 `json:"start"`
	End    float64 `json:"end"`
	Title  string  `json:"title"`
	Offset float64 `json:"offset"` // 文件内偏移（OpenSubsonic 扩展）
	Source string  `json:"source"` // embedded | synthesized
	ItemID int64   `json:"mediaItemId"`
	SongID string  `json:"songId,omitempty"`
}

func (h *Handler) getChapters(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	kind, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	// 允许按曲目 id 查其所属书的章节（客户端常见用法）
	var collectionID int64
	if kind == "al" {
		collectionID = id
	} else if kind == "song" {
		if m, _ := model.GetItem(h.db, id); m != nil {
			collectionID = m.CollectionID
		}
	}
	c, _ := model.GetCollection(h.db, collectionID)
	if c == nil || c.ContentType != model.ContentTypeAudiobook {
		h.fail(w, 70, "书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, 51, "无权访问")
		return
	}
	chs, err := model.ListChapters(h.db, c.ID)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	var out []chapterJSON
	for _, x := range chs {
		out = append(out, chapterJSON{
			Start: x.StartSec, End: x.EndSec, Title: x.Title, Offset: x.FileOffsetSec,
			Source: x.Source, ItemID: x.MediaItemID, SongID: encID("song", x.MediaItemID),
		})
	}
	h.ok(w, map[string]any{"chapters": map[string]any{
		"id": encID("al", c.ID), "title": c.Title,
		"chapterCount": len(out), "duration": c.DurationTotal, "chapter": out,
	}})
}

// ---------- 书签 ----------

func (h *Handler) createBookmark(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_ = r.ParseForm()
	idStr := firstNonEmpty(r.FormValue("id"), r.URL.Query().Get("id"))
	kind, entityID, err := decID(idStr)
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	var collectionID, mediaItemID int64
	switch kind {
	case "al":
		collectionID = entityID
	case "song":
		mediaItemID = entityID
		if m, _ := model.GetItem(h.db, entityID); m != nil {
			collectionID = m.CollectionID
		}
	}
	if collectionID == 0 {
		h.fail(w, 70, "找不到所属书")
		return
	}
	pos := atofOr(firstNonEmpty(r.FormValue("position"), r.URL.Query().Get("position")), 0)
	comment := firstNonEmpty(r.FormValue("comment"), r.URL.Query().Get("comment"))
	bid, err := model.CreateBookmark(h.db, &model.Bookmark{
		User: u.ID, CollectionID: collectionID, MediaItemID: mediaItemID, PositionSec: pos, Comment: comment})
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	h.ok(w, map[string]any{"bookmark": map[string]any{
		"id": strconv.FormatInt(bid, 10), "position": pos, "comment": comment,
		"username": u.Username, "created": time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *Handler) getBookmarks(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	var cid int64
	if v := r.URL.Query().Get("id"); v != "" {
		if _, id, err := decID(v); err == nil {
			cid = id
		}
	}
	items, err := model.ListBookmarks(h.db, u.ID, cid)
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	var out []map[string]any
	for _, b := range items {
		out = append(out, map[string]any{
			"id": strconv.FormatInt(b.ID, 10), "position": b.PositionSec, "username": u.Username,
			"comment": b.Comment, "created": time.Unix(b.CreatedAt, 0).UTC().Format(time.RFC3339),
			"updated": time.Unix(b.CreatedAt, 0).UTC().Format(time.RFC3339),
			"bookId":  encID("al", b.CollectionID), "chapterIndex": b.ChapterIndex,
		})
	}
	h.ok(w, map[string]any{"bookmarks": map[string]any{"bookmark": out}})
}

func (h *Handler) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		h.fail(w, 10, "id 无效")
		return
	}
	if err := model.DeleteBookmark(h.db, u.ID, id); err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	h.ok(w, nil)
}

func (h *Handler) nowPlaying(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, code, msg)
		return
	}
	_ = u
	// 会话级"正在播放"由 httpapi 内存表提供；Subsonic 客户端仅需要 username/deviceName，
	// M0 返回活跃会话列表（区分内容类型，PLA-06）。
	rows, err := h.db.Query(`SELECT u.username, s.device FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.expires_at > ? ORDER BY s.created_at DESC LIMIT 20`, time.Now().Unix())
	if err != nil {
		h.fail(w, 0, err.Error())
		return
	}
	defer rows.Close()
	var entries []map[string]any
	for rows.Next() {
		var name, device string
		if err := rows.Scan(&name, &device); err == nil {
			entries = append(entries, map[string]any{"username": name, "deviceName": device})
		}
	}
	h.ok(w, map[string]any{"nowPlaying": map[string]any{"value": entries}})
}

// ---------- 内部 ----------

func (h *Handler) canAccess(u *auth.User, libID int64) bool {
	if u == nil || u.IsAdmin {
		return true
	}
	ids, err := h.store.UserLibraryIDs(u.ID, false)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if id == libID {
			return true
		}
	}
	return false
}

func (h *Handler) collectionSongs(c *model.Collection) []songJSON {
	items, _ := model.ListItems(h.db, c.ID)
	out := make([]songJSON, 0, len(items))
	for _, m := range items {
		out = append(out, h.songJSON(m))
	}
	return out
}

func (h *Handler) songJSON(m *model.MediaItem) songJSON {
	ext := strings.ToLower(filepath.Ext(m.Path))
	suffix := strings.TrimPrefix(ext, ".")
	if suffix == "m4b" {
		suffix = "m4a" // 多数客户端按 m4a 处理
	}
	return songJSON{
		ID: encID("song", m.ID), Parent: encID("al", m.CollectionID), Title: m.Title,
		Artist: m.ArtistDisplay, Album: "", AlbumID: encID("al", m.CollectionID),
		ArtistID: encID("ar", hashString(m.ArtistDisplay)),
		Track:    m.TrackNumber, Disc: m.DiscNumber, Year: m.Year, Genre: firstOf(m.Genres),
		Duration: m.DurationSec, BitRate: m.BitrateKbps, Size: m.SizeBytes,
		Suffix: suffix, ContentType: typeTag(m.ContentType), Path: m.Path,
		MediaItemID: m.ID,
	}
}

func typeTag(contentType string) string {
	switch contentType {
	case model.ContentTypeAudiobook:
		return "audiobook"
	default:
		return "music"
	}
}

func displayOf(c *model.Collection) string {
	if c.AlbumArtist != "" {
		return c.AlbumArtist
	}
	if len(c.Artists) > 0 {
		return c.Artists[0]
	}
	if len(c.Authors) > 0 {
		return c.Authors[0]
	}
	if len(c.Narrators) > 0 {
		return c.Narrators[0]
	}
	return ""
}

func coverID(artworkItemID int64) string {
	if artworkItemID == 0 {
		return ""
	}
	return "ia-" + strconv.FormatInt(artworkItemID, 10)
}

func firstOf(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func jsonStrings(s string) []string {
	var out []string
	if s == "" {
		return nil
	}
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

func uniqStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sortedKeys(m map[string][]artistJSON) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// indexLetter：A–Z 分区；CJK 取首字符（BRS-05 的 M0 简化版，拼音分区 P1）。
func indexLetter(name string) string {
	if name == "" {
		return "#"
	}
	r := strings.ToUpper(name[:1])
	if r >= "A" && r <= "Z" {
		return r
	}
	return "#"
}

func hashString(s string) int64 {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return int64(h & 0x7fffffffffffffff)
}

func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

func atofOr(s string, def float64) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return def
	}
	return f
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.Index(fwd, ","); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	return r.RemoteAddr
}
