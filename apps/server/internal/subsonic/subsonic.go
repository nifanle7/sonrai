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
	"sonrai/internal/artwork"
	"sonrai/internal/lyrics"
	"sonrai/internal/model"
	"sonrai/internal/stream"
)

const apiVersion = "1.16.1"
const serverName = "sonrai"
const serverVersion = "0.3.7"

type Handler struct {
	db     *sql.DB
	log    *slog.Logger
	store  *auth.Store
	engine *stream.Engine
	art    *artwork.Store
}

func NewHandler(db *sql.DB, log *slog.Logger, store *auth.Store, engine *stream.Engine, art *artwork.Store) *Handler {
	return &Handler{db: db, log: log, store: store, engine: engine, art: art}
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
		{"getStarred", h.starred},   // 旧端点：响应元素名必须是 <starred>
		{"getStarred2", h.starred2},
		{"getScanStatus", h.scanStatus},
		{"getPlaylists", h.playlists},
		{"getArtistInfo2", h.artistInfo2},
		{"getGenres", h.genres},
		{"getSongsByGenre", h.songsByGenre},
		{"getTopSongs", h.topSongs},
		{"getRandomSongs", h.randomSongs},
		{"getPlayQueue", h.getPlayQueue},
		{"savePlayQueue", h.savePlayQueue},
		{"reportPlayback", h.reportPlayback},
		{"getStatistics", h.statistics},
		{"getCoverArt", h.coverArt},
		{"getLyricsBySongId", h.lyricsBySongID}, // OpenSubsonic songLyrics 扩展：lyricsList 结构
		{"getSimilarSongs", h.similarSongs},
		{"getSimilarSongs2", h.similarSongs},
		{"getPlaylist", h.getPlaylist},
		{"createPlaylist", h.createPlaylist},
		{"updatePlaylist", h.updatePlaylist},
		{"deletePlaylist", h.deletePlaylist},
		{"getUser", h.getUser},
		{"star", h.star},
		{"unstar", h.unstar},
		{"setRating", h.setRating},
		{"search3", h.search3},
		{"stream", h.stream},
		{"download", h.stream},
		{"scrobble", h.scrobble},
		{"songLyrics", h.songLyrics}, // OpenSubsonic 扩展（API-02）
		{"getLyrics", h.getLyrics},   // Subsonic 经典端点：按 artist/title 搜索歌词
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

func (h *Handler) ok(w http.ResponseWriter, r *http.Request, payload map[string]any) {
	resp := map[string]any{
		"version": apiVersion, "type": serverName, "serverVersion": serverVersion,
		"openSubsonic": true, "status": "ok",
	}
	for k, v := range payload {
		resp[k] = v
	}
	h.write(w, r, map[string]any{"subsonic-response": resp})
}

// Subsonic 错误码（规范）：10 必填参数缺失 / 40 认证失败 / 51 权限不足 / 70 实体不存在。
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, code int, msg string) {
	h.write(w, r, map[string]any{"subsonic-response": map[string]any{
		"version": apiVersion, "type": serverName, "serverVersion": serverVersion,
		"openSubsonic": true, "status": "failed",
		"error": map[string]any{"code": code, "message": msg},
	}})
}

func (h *Handler) write(w http.ResponseWriter, r *http.Request, v any) {
	// Subsonic 规范：f 缺省为 xml；仅 f=json/jsonp 返回 JSON。
	// 音流等客户端不发 f 参数且按 XML 解析，必须遵守此默认。
	if wantsXML(r.URL.Query().Get("f")) {
		b, err := marshalSubsonicXML(v)
		if err == nil {
			w.Header().Set("Content-Type", "application/xml;charset=UTF-8")
			_, _ = w.Write(b)
			return
		}
		h.log.Warn("XML 序列化失败，回退 JSON", "err", err)
	} else {
		// JSON 模式：把内部 #text 约定转成规范要求的 value 字段。
		v = normalizeJSONText(v)
	}
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	_ = json.NewEncoder(w).Encode(v)
}

// authed 解析 Subsonic 凭据：u+p（明文/enc:）或 u+t+s（token+salt）或直接 token/API Key 作为 t。
func (h *Handler) authed(r *http.Request) (*auth.User, int, string) {
	// ParseForm 合并 URL query 与 POST 表单体（OpenSubsonic formPost 扩展）。
	if err := r.ParseForm(); err != nil {
		return nil, 10, "参数解析失败"
	}
	q := r.Form
	// OpenSubsonic 标准：apiKey 参数单独使用，且不能带 u。
	// 支持后客户端可只用 API Key 登录（无需账号密码）。
	if key := q.Get("apiKey"); key != "" {
		if u, err := h.store.APIKeyUser(key); err == nil {
			return u, 0, ""
		}
		return nil, 40, "认证失败"
	}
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
	if t != "" && username == "" {
		// 无 u 但有 t：按 API Key 语义处理（OpenSubsonic 允许）。
		if u, err := h.store.APIKeyUser(t); err == nil {
			return u, 0, ""
		}
		return nil, 40, "认证失败"
	}
	if t != "" {
		if u, err := h.store.SessionUser(t); err == nil && u.Username == username {
			return u, 0, ""
		}
		if u, err := h.store.APIKeyUser(t); err == nil && u.Username == username {
			return u, 0, ""
		}
		// Subsonic 标准 token+salt：t = md5(password + salt)。
		// 服务端用加密保存的口令副本复算 token（不落明文，见 auth/token.go）。
		if salt := q.Get("s"); salt != "" && h.store.CheckSubsonicToken(username, t, salt) {
			u, err := h.store.GetUserByUsername(username)
			if err == nil {
				return u, 0, ""
			}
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
		h.fail(w, r, code, msg)
		return
	}
	h.ok(w, r, nil)
}

func (h *Handler) openSubsonicExtensions(w http.ResponseWriter, r *http.Request) {
	// OpenSubsonic 规范：getOpenSubsonicExtensions 必须公开访问，不要求认证。
	// 音流（Musiver）等客户端在登录阶段无凭据调用它来探测扩展支持。
	h.ok(w, r, map[string]any{"openSubsonicExtensions": []map[string]any{
		{"name": "transcodeOffset", "versions": []int{1}},
		{"name": "formPost", "versions": []int{1}},
		{"name": "songLyrics", "versions": []int{1}},
	}})
}

func (h *Handler) license(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	h.ok(w, r, map[string]any{"license": map[string]any{"valid": true}})
}

type musicFolderJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) musicFolders(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	libs, err := model.ListLibraries(h.db)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	folders := []musicFolderJSON{}
	for _, l := range libs {
		if !h.canAccess(u, l.ID) {
			continue
		}
		folders = append(folders, musicFolderJSON{ID: l.ID, Name: fmt.Sprintf("%s · %s", l.Name, l.ContentType)})
	}
	h.ok(w, r, map[string]any{"musicFolders": map[string]any{"musicFolder": folders}})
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
		h.fail(w, r, code, msg)
		return
	}
	names, counts, err := h.artistFacets(u)
	if err != nil {
		h.fail(w, r, 0, err.Error())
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
	h.ok(w, r, map[string]any{"artists": map[string]any{"ignored": "", "index": idxs}})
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
	// 音乐艺术家只取音乐专辑的 album_artist：
	// 混入会把有声书作者（刘慈欣）和客户端伪艺术家（_broadcast_）显示成"未知"。
	rows, err := h.db.Query(`SELECT album_artist, library_id FROM collections WHERE content_type='music'`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var aa string
		var lid int64
		if err := rows.Scan(&aa, &lid); err != nil {
			continue
		}
		if !allowed[lid] {
			continue
		}
		if !isRealArtistName(aa) {
			continue
		}
		counts[aa]++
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
		h.fail(w, r, code, msg)
		return
	}
	id := r.URL.Query().Get("id")
	kind, n, err := decID(id)
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	name := h.artistNameByHash(n, kind)
	albums, err := h.albumsForArtist(u, name)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, map[string]any{"artist": map[string]any{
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
	Duration    int64   `json:"duration"`   // 秒（Subsonic XSD 为整型）
	Created     string  `json:"created,omitempty"`
	Year        int     `json:"year,omitempty"`
	Genre       string  `json:"genre,omitempty"`
	Type        string  `json:"contentType,omitempty"` // OpenSubsonic
	Compilation bool    `json:"compilation,omitempty"`
	Starred     string  `json:"starred,omitempty"`
	UserRating  int     `json:"userRating,omitempty"`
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
			SongCount: n, Duration: int64(dur), Year: year, Genre: firstOf(jsonStrings(genres)),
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
	Duration    int64   `json:"duration"`   // 秒（Subsonic XSD 为整型）
	BitRate     int     `json:"bitRate,omitempty"`
	Size        int64   `json:"size,omitempty"`
	Suffix      string  `json:"suffix,omitempty"`
	ContentType string  `json:"contentType"`
	Path        string  `json:"path,omitempty"`
	CoverArt    string  `json:"coverArt,omitempty"`
	Created     string  `json:"created,omitempty"`
	PlayCount   int64   `json:"playCount,omitempty"`
	MediaItemID int64   `json:"mediaItemId,omitempty"`
	Starred     string  `json:"starred,omitempty"`    // 收藏时间（RFC3339，空=未收藏）
	UserRating  int     `json:"userRating,omitempty"` // 1-5 星
	Played      string  `json:"played,omitempty"`     // 最后播放时间（RFC3339）
}

func (h *Handler) album(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	c, err := model.GetCollection(h.db, id)
	if err != nil || c == nil {
		h.fail(w, r, 70, "专辑/书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, r, 51, "无权访问该曲库")
		return
	}
	songs := h.collectionSongs(c)
	h.decorateSongs(u, songs)
	entries := map[string]any{
		"id": encID("al", c.ID), "name": c.Title, "title": c.Title, "artist": displayOf(c),
		"songCount": len(songs), "duration": int64(c.DurationSec),
		"created": time.Unix(0, 0).Format(time.RFC3339), "coverArt": coverID(c.ArtworkItemID),
	}
	// 专辑自身的收藏/评分状态
	if model.IsFavorite(h.db, u.ID, "collection", c.ID) {
		entries["starred"] = time.Now().UTC().Format(time.RFC3339)
	}
	if r0 := model.GetRating(h.db, u.ID, "collection", c.ID); r0 > 0 {
		entries["userRating"] = r0
	}
	if c.ContentType == model.ContentTypeAudiobook {
		entries["contentType"] = "audiobook"
		entries["authors"] = c.Authors
		entries["narrators"] = c.Narrators
		entries["series"] = c.Series
		entries["seriesPosition"] = c.SeriesPosition
		entries["chapterSource"] = c.ChapterSource
	}
	// Subsonic/ID3 规范：getAlbum 的 song 列表应嵌套在 album 内（AlbumID3WithSongs）。
	// 音流等 XML 客户端按此结构解析才能拿到曲目并播放。
	entries["song"] = songs
	payload := map[string]any{"album": entries}
	if !wantsXML(r.URL.Query().Get("f")) {
		// JSON 客户端兼容：部分老客户端也读顶层 song。
		payload["song"] = songs
	}
	h.ok(w, r, payload)
}

func (h *Handler) song(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	sj := []songJSON{h.songJSONWithAlbum(m)}
	h.decorateSongs(u, sj)
	h.ok(w, r, map[string]any{"song": sj[0]})
}

// songLyrics 对应 OpenSubsonic songLyrics.view（API-02）：返回逐行同步歌词。
// 读取同名 .lrc/.txt（LIB-11），与 Web /me/lyrics 同源；书态不提供歌词。
func (h *Handler) songLyrics(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	if m.ContentType == "audiobook" {
		h.fail(w, r, 70, "有声书无歌词")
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
		h.fail(w, r, 70, "无歌词")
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
	h.ok(w, r, map[string]any{"lyrics": out})
}

func (h *Handler) albumList2(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	q := r.URL.Query()
	listType := q.Get("type")
	limit := atoiOr(q.Get("size"), 50)
	offset := atoiOr(q.Get("offset"), 0)

	cq := model.CollectionQuery{Limit: limit, Offset: offset}
	cq.ContentType = "music" // 统计/列表默认只给音乐（有声书走 books 族）
	switch listType {
	case "newest":
		cq.SortBy, cq.Order = "addedAt", "desc"
	case "recent":
		// 最近收听：按最后播放/收听时间（PLA-06）
		cq.SortBy, cq.Order = "lastListened", "desc"
		cq.UserID = u.ID
	case "frequent":
		// 最常播放：按真实播放次数（BRS-02）
		cq.SortBy, cq.Order = "playCount", "desc"
	case "highest":
		// 最高评分：按用户评分（BRS-02）
		cq.SortBy, cq.Order = "rating", "desc"
		cq.UserID = u.ID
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
		h.fail(w, r, 0, err.Error())
		return
	}
	var albums []albumJSON
	for _, c := range list {
		if !h.canAccess(u, c.LibraryID) {
			continue
		}
		albums = append(albums, h.albumJSON(c))
	}
	h.ok(w, r, map[string]any{"albumList2": map[string]any{"album": albums}})
}

func (h *Handler) albumJSON(c *model.Collection) albumJSON {
	return albumJSON{
		ID: encID("al", c.ID), Parent: encID("mf", c.LibraryID), Name: c.Title, Title: c.Title,
		Artist: displayOf(c), ArtistID: encID("ar", hashString(displayOf(c))),
		CoverArt: coverID(c.ArtworkItemID), SongCount: c.NumItems, Duration: int64(c.DurationSec),
		Year: c.Year, Genre: firstOf(c.Genres), Type: typeTag(c.ContentType), Compilation: c.Compilation,
	}
}

func (h *Handler) starred2(w http.ResponseWriter, r *http.Request) {
	h.starredAs(w, r, "starred2")
}

// starredAs 按指定元素名输出收藏结果（getStarred → <starred>，getStarred2 → <starred2>）。
func (h *Handler) starredAs(w http.ResponseWriter, r *http.Request, elem string) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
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
		if m, _ := model.GetItem(h.db, id); isMusicItem(m) && h.canAccess(u, m.LibraryID) {
			songs = append(songs, h.songJSONWithAlbum(m))
		}
	}
	h.ok(w, r, map[string]any{elem: map[string]any{"song": songs, "album": albums, "artist": []artistJSON{}}})
}

func (h *Handler) search3(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	songs, albums, artists := []songJSON{}, []albumJSON{}, []artistJSON{}
	// 音流（Musiver）等客户端用 query=""（字面双引号）或空串表示"列出全部歌曲"。
	bare := strings.Trim(q, `"`)
	bare = strings.TrimSpace(bare)
	if bare == "" {
		// 全库浏览（音流用 query="" 表示"全部音乐"）：
		// 必须支持 songOffset/albumOffset/artistOffset 分页，否则客户端每页拿到
		// 同一批数据，追加后就是"曲目重复"。仅返回音乐，不含有声书。
		songCount := atoiOr(r.URL.Query().Get("songCount"), 100)
		songOffset := atoiOr(r.URL.Query().Get("songOffset"), 0)
		albumCount := atoiOr(r.URL.Query().Get("albumCount"), 0)
		albumOffset := atoiOr(r.URL.Query().Get("albumOffset"), 0)
		artistCount := atoiOr(r.URL.Query().Get("artistCount"), 0)
		artistOffset := atoiOr(r.URL.Query().Get("artistOffset"), 0)

		if albumCount > 0 {
			list, _, err := model.ListCollections(h.db, model.CollectionQuery{ContentType: "music", SortBy: "addedAt", Order: "desc", Limit: albumCount, Offset: albumOffset})
			if err == nil {
				for _, c := range list {
					if !h.canAccess(u, c.LibraryID) {
						continue
					}
					albums = append(albums, h.albumJSON(c))
				}
			}
		}
		if songCount > 0 {
			if ms, err := model.SearchItemsPage(h.db, "%", "music", songCount, songOffset); err == nil {
				for _, m := range ms {
					if !h.canAccess(u, m.LibraryID) {
						continue
					}
					songs = append(songs, h.songJSONWithAlbum(m))
				}
			}
		}
		if artistCount > 0 {
			names, counts, _ := h.artistFacets(u)
			for i := artistOffset; i < len(names) && len(artists) < artistCount; i++ {
				artists = append(artists, artistJSON{ID: encID("ar", hashString(names[i])), Name: names[i], AlbumCount: counts[i]})
			}
		}
		h.decorateSongs(u, songs)
		h.decorateAlbums(u, albums)
		h.ok(w, r, map[string]any{"searchResult3": map[string]any{"song": songs, "album": albums, "artist": artists}})
		return
	}
	like := "%" + strings.ToLower(bare) + "%"
	if cs, err := model.SearchCollectionsLike(h.db, like, 30); err == nil {
		for _, c := range cs {
			if !h.canAccess(u, c.LibraryID) {
				continue
			}
			albums = append(albums, h.albumJSON(c))
		}
	}
	songCount := atoiOr(r.URL.Query().Get("songCount"), 0)
	songOffset := atoiOr(r.URL.Query().Get("songOffset"), 0)
	if songCount == 0 {
		songCount = 30
	}
	if ms, err := model.SearchItemsPage(h.db, like, "music", songCount, songOffset); err == nil {
		for _, m := range ms {
			if !h.canAccess(u, m.LibraryID) {
				continue
			}
			songs = append(songs, h.songJSONWithAlbum(m))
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
	h.decorateSongs(u, songs)
	h.decorateAlbums(u, albums)
	h.ok(w, r, map[string]any{"searchResult3": map[string]any{"song": songs, "album": albums, "artist": artists}})
}

// ---------- 串流 ----------

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	if m.Protected {
		// ABD-13 硬边界：明确拒绝并给出原因
		h.fail(w, r, 40, "DRM 保护文件：不解析、不转码、不播放；请在购买平台合法导出为 MP3/M4B")
		return
	}
	q := r.URL.Query()
	target := q.Get("format")
	maxBitrate := atoiOr(q.Get("maxBitRate"), 0)
	if maxBitrate > 0 && u.MaxBitrate > 0 && maxBitrate > u.MaxBitrate {
		maxBitrate = u.MaxBitrate
	}
	// OpenSubsonic transcodeOffset：以秒给出文件内起点
	// OpenSubsonic transcodeOffset 规范的参数名是 timeOffset。
	// 客户端看到我们声明该扩展后，会在续播/起播时带上 timeOffset；之前未解析，
	// 导致总是从头返回、客户端再 seek 回去 —— 表现为进度条开始播放时快速抖动。
	offset := atofOr(q.Get("timeOffset"),
		atofOr(q.Get("offsetSeconds"), atofOr(q.Get("offset"), 0)))
	tempo := atofOr(q.Get("tempo"), 0)
	ext := strings.ToLower(filepath.Ext(m.Path))
	// estimateContentLength=true 时，转码响应要带预估 Content-Length（Subsonic 1.8+）。
	// 没有它客户端只能按 chunked 流猜测总时长，估算值随网速波动 → 进度条总时长来回跳。
	// 预估口径：剩余时长 × 目标码率 + 3% 余量（与 Subsonic 官方行为一致）。
	estimate := strings.EqualFold(q.Get("estimateContentLength"), "true")
	if estimate && stream.NeedsEncode(ext, target, "mp3") {
		br := maxBitrate
		if br <= 0 {
			br = 192 // 与 stream engine 的默认码率档一致
		}
		remain := m.DurationSec - offset
		if remain > 0 {
			est := int64(float64(br) * 1000 / 8 * remain * 1.03)
			w.Header().Set("Content-Length", strconv.FormatInt(est, 10))
			w.Header().Set("X-Content-Length-Only", "true") // 调试标记：该长度为估算
		}
	}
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
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	_ = r.PostForm
	idStr := firstNonEmpty(r.FormValue("id"), r.URL.Query().Get("id"))
	if idStr == "" {
		h.fail(w, r, 10, "id 必填")
		return
	}
	_, mediaID, err := decID(idStr)
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, _ := model.GetItem(h.db, mediaID)
	if m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	sub := firstNonEmpty(r.FormValue("submission"), r.URL.Query().Get("submission"))
	if sub != "true" {
		h.ok(w, r, nil) // 正在播放通知：M0 不入库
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
			h.fail(w, r, 0, err.Error())
			return
		}
		h.ok(w, r, nil)
		return
	}
	// 音乐：仅在过 50% 或 30 秒时计次（BRS-14 口径由客户端判定，服务端此处记录一次）
	_ = model.RecordPlay(h.db, u.ID, m.ID, m.CollectionID)
	h.ok(w, r, nil)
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
	Duration      int64   `json:"duration"`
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
		h.fail(w, r, code, msg)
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
		h.fail(w, r, 0, err.Error())
		return
	}
	var books []bookJSON
	for _, c := range list {
		if !h.canAccess(u, c.LibraryID) {
			continue
		}
		books = append(books, h.bookJSON(c))
	}
	h.ok(w, r, map[string]any{"books": map[string]any{"book": books}})
}

func (h *Handler) getBook(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	c, _ := model.GetCollection(h.db, id)
	if c == nil {
		h.fail(w, r, 70, "书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	h.ok(w, r, map[string]any{"book": h.bookJSON(c)})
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
		CoverArt: coverID(c.ArtworkItemID), Duration: int64(c.DurationTotal), Genre: firstOf(c.Genres),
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
		h.fail(w, r, code, msg)
		return
	}
	kind, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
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
		h.fail(w, r, 70, "书不存在")
		return
	}
	if !h.canAccess(u, c.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	chs, err := model.ListChapters(h.db, c.ID)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	var out []chapterJSON
	for _, x := range chs {
		out = append(out, chapterJSON{
			Start: x.StartSec, End: x.EndSec, Title: x.Title, Offset: x.FileOffsetSec,
			Source: x.Source, ItemID: x.MediaItemID, SongID: encID("song", x.MediaItemID),
		})
	}
	h.ok(w, r, map[string]any{"chapters": map[string]any{
		"id": encID("al", c.ID), "title": c.Title,
		"chapterCount": len(out), "duration": int64(c.DurationTotal), "chapter": out,
	}})
}

// ---------- 书签 ----------

func (h *Handler) createBookmark(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	idStr := firstNonEmpty(r.FormValue("id"), r.URL.Query().Get("id"))
	kind, entityID, err := decID(idStr)
	if err != nil {
		h.fail(w, r, 10, "id 无效")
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
		h.fail(w, r, 70, "找不到所属书")
		return
	}
	pos := atofOr(firstNonEmpty(r.FormValue("position"), r.URL.Query().Get("position")), 0)
	comment := firstNonEmpty(r.FormValue("comment"), r.URL.Query().Get("comment"))
	bid, err := model.CreateBookmark(h.db, &model.Bookmark{
		User: u.ID, CollectionID: collectionID, MediaItemID: mediaItemID, PositionSec: pos, Comment: comment})
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, map[string]any{"bookmark": map[string]any{
		"id": strconv.FormatInt(bid, 10), "position": pos, "comment": comment,
		"username": u.Username, "created": time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *Handler) getBookmarks(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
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
		h.fail(w, r, 0, err.Error())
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
	h.ok(w, r, map[string]any{"bookmarks": map[string]any{"bookmark": out}})
}

func (h *Handler) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	if err := model.DeleteBookmark(h.db, u.ID, id); err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, nil)
}

func (h *Handler) nowPlaying(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = u
	// 会话级"正在播放"由 httpapi 内存表提供；Subsonic 客户端仅需要 username/deviceName，
	// M0 返回活跃会话列表（区分内容类型，PLA-06）。
	rows, err := h.db.Query(`SELECT u.username, s.device FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.expires_at > ? ORDER BY s.created_at DESC LIMIT 20`, time.Now().Unix())
	if err != nil {
		h.fail(w, r, 0, err.Error())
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
	h.ok(w, r, map[string]any{"nowPlaying": map[string]any{"value": entries}})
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
		sj := h.songJSON(m)
		sj.Album = c.Title
		out = append(out, sj)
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
		Duration: int64(m.DurationSec), BitRate: m.BitrateKbps, Size: m.SizeBytes,
		Suffix: suffix, ContentType: typeTag(m.ContentType), Path: m.Path,
		MediaItemID: m.ID,
	}
}

// songJSONWithAlbum 在 songJSON 基础上补齐 album 名称（客户端常依赖此字段归类/显示曲目）。
func (h *Handler) songJSONWithAlbum(m *model.MediaItem) songJSON {
	sj := h.songJSON(m)
	if c, _ := model.GetCollection(h.db, m.CollectionID); c != nil {
		sj.Album = c.Title
	}
	return sj
}

// isMusicItem 判断媒体项是否为音乐（而非有声书/播客）。
// Subsonic 的 song/search/starred 语义只应返回音乐；有声书走 books 族端点。
func isMusicItem(m *model.MediaItem) bool {
	return m != nil && m.ContentType == model.ContentTypeMusic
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


// isRealArtistName 过滤空名与客户端伪艺术家（_broadcast_ 等）。
// 这些名字在客户端会渲染成"未知"，属于噪音。
func isRealArtistName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "_broadcast_") || lower == "various artists" || lower == "unknown" {
		return false
	}
	return true
}
