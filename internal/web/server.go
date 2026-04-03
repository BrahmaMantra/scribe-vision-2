package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/scribe-vision-2/internal/pipeline"
	"github.com/scribe-vision-2/internal/scraper"
	"github.com/scribe-vision-2/internal/store"
)

type Server struct {
	db       *store.DB
	pipe     *pipeline.Pipeline
	scrapers map[string]scraper.Scraper
	pages    map[string]*template.Template
}

var funcMap = template.FuncMap{
	"statusColor": statusColor,
	"statusLabel": statusLabel,
}

func mustParsePage(name string) *template.Template {
	// Parse layout first as the base
	base := template.Must(template.New("base").Funcs(funcMap).ParseFiles(
		"internal/web/templates/layout.html",
	))
	// Clone and add page-specific template
	t := template.Must(base.Clone())
	template.Must(t.ParseFiles("internal/web/templates/" + name))
	return t
}

func NewServer(db *store.DB, pipe *pipeline.Pipeline, scrapers map[string]scraper.Scraper) *Server {
	pages := map[string]*template.Template{
		"index.html": mustParsePage("index.html"),
		"novel.html": mustParsePage("novel.html"),
		"task.html":  mustParsePage("task.html"),
	}
	return &Server{
		db:       db,
		pipe:     pipe,
		scrapers: scrapers,
		pages:    pages,
	}
}

func (s *Server) render(w http.ResponseWriter, page string, data any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "template not found: "+page, 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		slog.Error("render failed", "page", page, "err", err)
	}
}

func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	// Pages
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /novels/{id}", s.handleNovelDetail)
	mux.HandleFunc("GET /tasks/{id}", s.handleTaskDetail)

	// API
	mux.HandleFunc("POST /api/novels", s.handleCreateNovel)
	mux.HandleFunc("POST /api/chapters/{id}/run", s.handleRunChapter)
	mux.HandleFunc("GET /api/tasks/{id}/progress", s.handleTaskProgress)

	// Static
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))

	// Health
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "scribe-vision-2"})
	})
}

// ── Page Handlers ───────────────────────────────────────

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	novels, _ := s.db.ListNovels()
	s.render(w, "index.html", map[string]interface{}{
		"Novels": novels,
	})
}

func (s *Server) handleNovelDetail(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	novel, err := s.db.GetNovel(id)
	if err != nil {
		http.Error(w, "novel not found", 404)
		return
	}
	chapters, _ := s.db.ListChapters(id)
	tasks, _ := s.db.ListTasks(id)

	s.render(w, "novel.html", map[string]interface{}{
		"Novel":    novel,
		"Chapters": chapters,
		"Tasks":    tasks,
	})
}

func (s *Server) handleTaskDetail(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	task, err := s.db.GetTask(id)
	if err != nil {
		http.Error(w, "task not found", 404)
		return
	}
	s.render(w, "task.html", map[string]interface{}{
		"Task": task,
	})
}

// ── API Handlers ────────────────────────────────────────

func (s *Server) handleCreateNovel(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	url := r.FormValue("url")
	if url == "" {
		http.Error(w, "url is required", 400)
		return
	}

	platform := scraper.DetectPlatform(url)
	sc, ok := s.scrapers[string(platform)]
	if !ok {
		http.Error(w, fmt.Sprintf("unsupported platform: %s", platform), 400)
		return
	}

	slog.Info("scraping novel", "url", url, "platform", platform)

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	meta, err := sc.FetchNovelMeta(ctx, url)
	if err != nil {
		http.Error(w, "scrape failed: "+err.Error(), 500)
		return
	}

	// 存储小说
	novel := &store.Novel{
		Title:     meta.Title,
		Author:    meta.Author,
		SourceURL: url,
		Platform:  meta.Platform,
	}
	if err := s.db.InsertNovel(novel); err != nil {
		http.Error(w, "db error: "+err.Error(), 500)
		return
	}

	// 存储章节
	for _, ch := range meta.Chapters {
		s.db.InsertChapter(&store.Chapter{
			NovelID:   novel.ID,
			Index:     ch.Index,
			Title:     ch.Title,
			SourceURL: ch.URL,
		})
	}

	w.Header().Set("HX-Redirect", fmt.Sprintf("/novels/%d", novel.ID))
	w.WriteHeader(200)
}

func (s *Server) handleRunChapter(w http.ResponseWriter, r *http.Request) {
	chapterID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)

	chapter, err := s.db.GetChapterWithContent(chapterID)
	if err != nil {
		http.Error(w, "chapter not found", 404)
		return
	}

	if chapter.Content == "" {
		platform := ""
		if novel, err := s.db.GetNovel(chapter.NovelID); err == nil {
			platform = novel.Platform
		}
		if sc, ok := s.scrapers[platform]; ok {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			content, err := sc.FetchChapterContent(ctx, chapter.SourceURL)
			if err != nil {
				http.Error(w, "scrape chapter failed: "+err.Error(), 500)
				return
			}
			chapter.Content = content
			s.db.Exec("UPDATE chapters SET content=?, word_count=? WHERE id=?",
				content, len([]rune(content)), chapterID)
		}
	}

	task := &store.Task{NovelID: chapter.NovelID, ChapterID: chapterID}
	if err := s.db.InsertTask(task); err != nil {
		http.Error(w, "create task failed: "+err.Error(), 500)
		return
	}

	go func() {
		ctx := context.Background()
		if err := s.pipe.RunChapter(ctx, task.ID, chapterID); err != nil {
			slog.Error("pipeline failed", "task_id", task.ID, "err", err)
		}
	}()

	w.Header().Set("HX-Redirect", fmt.Sprintf("/tasks/%d", task.ID))
	w.WriteHeader(200)
}

func (s *Server) handleTaskProgress(w http.ResponseWriter, r *http.Request) {
	taskID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			info := s.pipe.GetProgress(taskID)
			if info == nil {
				if task, err := s.db.GetTask(taskID); err == nil {
					info = &pipeline.ProgressInfo{
						Status:   task.Status,
						Progress: task.Progress,
					}
				}
			}
			if info != nil {
				data, _ := json.Marshal(info)
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()

				if info.Status == "done" || info.Status == "error" {
					return
				}
			}
		}
	}
}

// ── Helpers ─────────────────────────────────────────────

func statusColor(status string) string {
	switch status {
	case "pending":
		return "#ffa500"
	case "done":
		return "#00cc66"
	case "error":
		return "#ff4444"
	default:
		return "#00aaff"
	}
}

func statusLabel(status string) string {
	labels := map[string]string{
		"pending":     "等待中",
		"scraping":    "爬取中",
		"summarizing": "生成分镜",
		"generating":  "生成图片/语音",
		"composing":   "合成视频",
		"publishing":  "发布中",
		"done":        "完成",
		"error":       "出错",
	}
	if l, ok := labels[status]; ok {
		return l
	}
	return status
}
