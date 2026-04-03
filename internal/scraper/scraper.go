package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ── Platform detection ──────────────────────────────────

type Platform string

const (
	PlatformQidian  Platform = "qidian"
	PlatformFanqie  Platform = "fanqie"
	PlatformUnknown Platform = "unknown"
)

func DetectPlatform(url string) Platform {
	switch {
	case strings.Contains(url, "qidian.com"):
		return PlatformQidian
	case strings.Contains(url, "fanqie") || strings.Contains(url, "changdunovel"):
		return PlatformFanqie
	default:
		return PlatformUnknown
	}
}

// ── Types ───────────────────────────────────────────────

type NovelMeta struct {
	Title    string
	Author   string
	Platform string
	Chapters []ChapterMeta
}

type ChapterMeta struct {
	Index int
	Title string
	URL   string
}

// ── Scraper interface ───────────────────────────────────

type Scraper interface {
	FetchNovelMeta(ctx context.Context, url string) (*NovelMeta, error)
	FetchChapterContent(ctx context.Context, chapterURL string) (string, error)
}

// ── Fanqie Scraper (pure HTTP, no browser needed) ───────

const (
	fanqieBase       = "https://fanqienovel.com"
	fanqieReaderAPI  = fanqieBase + "/api/reader/full?itemId="
	fanqieDirAPI     = fanqieBase + "/api/reader/directory/detail?bookId="
	fanqieUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

type FanqieScraper struct {
	client *http.Client
}

func NewFanqieScraper() *FanqieScraper {
	return &FanqieScraper{
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *FanqieScraper) doGet(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", fanqieUserAgent)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}

// ── Novel meta: use HTML page (SSR) for title/author + API for chapter list ──

type fanqieDirResp struct {
	Data struct {
		ChapterListWithVolume [][]struct {
			ItemID   string `json:"itemId"`
			Title    string `json:"title"`
			NeedPay  int    `json:"needPay"`
		} `json:"chapterListWithVolume"`
	} `json:"data"`
}

func (s *FanqieScraper) FetchNovelMeta(ctx context.Context, url string) (*NovelMeta, error) {
	bookID := ExtractBookID(url)
	if bookID == "" {
		return nil, fmt.Errorf("cannot extract book ID from URL: %s", url)
	}
	slog.Info("scraping novel meta via HTTP", "url", url, "bookID", bookID)

	// 1. Fetch HTML page for title & author (SSR)
	htmlBytes, err := s.doGet(ctx, fanqieBase+"/page/"+bookID)
	if err != nil {
		return nil, fmt.Errorf("fetch novel page: %w", err)
	}
	html := string(htmlBytes)

	title := extractBetween(html, "<h1>", "</h1>")
	author := ""
	// Author is in: <span class="author-name-text">NAME</span>
	// or near "author" class
	if m := regexp.MustCompile(`author-name-text[^>]*>([^<]+)<`).FindStringSubmatch(html); len(m) >= 2 {
		author = strings.TrimSpace(m[1])
	}
	if author == "" {
		// Fallback: find second match after "author" class
		if m := regexp.MustCompile(`class="[^"]*author[^"]*"[^>]*>[^<]*<[^>]*>([^<]+)<`).FindStringSubmatch(html); len(m) >= 2 {
			author = strings.TrimSpace(m[1])
		}
	}

	slog.Info("novel page parsed", "title", title, "author", author)

	// 2. Fetch chapter directory via API
	dirBytes, err := s.doGet(ctx, fanqieDirAPI+bookID)
	if err != nil {
		return nil, fmt.Errorf("fetch directory API: %w", err)
	}

	var dirResp fanqieDirResp
	if err := json.Unmarshal(dirBytes, &dirResp); err != nil {
		return nil, fmt.Errorf("parse directory JSON: %w", err)
	}

	chapters := []ChapterMeta{}
	idx := 0
	for _, volume := range dirResp.Data.ChapterListWithVolume {
		for _, ch := range volume {
			idx++
			chapters = append(chapters, ChapterMeta{
				Index: idx,
				Title: ch.Title,
				URL:   fanqieBase + "/reader/" + ch.ItemID,
			})
		}
	}

	slog.Info("novel meta scraped", "title", title, "author", author, "chapters", len(chapters))

	return &NovelMeta{
		Title:    title,
		Author:   author,
		Platform: string(PlatformFanqie),
		Chapters: chapters,
	}, nil
}

// ── Chapter content: use API ────────────────────────────

type fanqieChapterResp struct {
	Data struct {
		ChapterData struct {
			Title   string `json:"title"`
			Content string `json:"content"`
		} `json:"chapterData"`
	} `json:"data"`
}

func (s *FanqieScraper) FetchChapterContent(ctx context.Context, chapterURL string) (string, error) {
	// Extract item ID from URL like /reader/7232605390096368186
	itemID := ""
	if m := regexp.MustCompile(`/reader/(\d+)`).FindStringSubmatch(chapterURL); len(m) >= 2 {
		itemID = m[1]
	}
	if itemID == "" {
		return "", fmt.Errorf("cannot extract item ID from: %s", chapterURL)
	}
	slog.Info("scraping chapter via API", "itemID", itemID)

	body, err := s.doGet(ctx, fanqieReaderAPI+itemID)
	if err != nil {
		return "", fmt.Errorf("fetch chapter API: %w", err)
	}

	var chResp fanqieChapterResp
	if err := json.Unmarshal(body, &chResp); err != nil {
		return "", fmt.Errorf("parse chapter JSON: %w", err)
	}

	// Content is HTML with <p> tags; strip tags to get plain text
	content := chResp.Data.ChapterData.Content
	content = stripHTMLTags(content)
	content = strings.TrimSpace(content)

	if len([]rune(content)) < 50 {
		return "", fmt.Errorf("chapter content too short (%d chars), may be locked", len([]rune(content)))
	}

	slog.Info("chapter scraped", "title", chResp.Data.ChapterData.Title, "chars", len([]rune(content)))
	return content, nil
}

// ── Qidian Scraper (placeholder) ────────────────────────

type QidianScraper struct{}

func NewQidianScraper() *QidianScraper {
	return &QidianScraper{}
}

func (s *QidianScraper) FetchNovelMeta(ctx context.Context, url string) (*NovelMeta, error) {
	return nil, fmt.Errorf("qidian scraper: not yet implemented, use fanqie first")
}

func (s *QidianScraper) FetchChapterContent(ctx context.Context, chapterURL string) (string, error) {
	return "", fmt.Errorf("qidian scraper: not yet implemented")
}

// ── Helpers ─────────────────────────────────────────────

var (
	fanqieBookIDRegex = regexp.MustCompile(`fanqienovel\.com/page/(\d+)`)
	qidianBookIDRegex = regexp.MustCompile(`qidian\.com/book/(\d+)`)
	htmlTagRegex      = regexp.MustCompile(`<[^>]*>`)
)

func ExtractBookID(url string) string {
	for _, re := range []*regexp.Regexp{fanqieBookIDRegex, qidianBookIDRegex} {
		if m := re.FindStringSubmatch(url); len(m) >= 2 {
			return m[1]
		}
	}
	return ""
}

func extractBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	i += len(start)
	j := strings.Index(s[i:], end)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[i : i+j])
}

func stripHTMLTags(s string) string {
	// Replace </p><p> with newlines, then strip all tags
	s = strings.ReplaceAll(s, "</p><p>", "\n")
	s = strings.ReplaceAll(s, "</p>", "\n")
	s = strings.ReplaceAll(s, "<p>", "")
	s = htmlTagRegex.ReplaceAllString(s, "")
	// Clean up multiple newlines
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}
