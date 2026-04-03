package main

import (
	"context"
	"bufio"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/scribe-vision-2/internal/config"
	"github.com/scribe-vision-2/internal/douyin"
	"github.com/scribe-vision-2/internal/imagery"
	"github.com/scribe-vision-2/internal/llm"
	"github.com/scribe-vision-2/internal/pipeline"
	"github.com/scribe-vision-2/internal/scraper"
	"github.com/scribe-vision-2/internal/store"
	"github.com/scribe-vision-2/internal/tts"
	"github.com/scribe-vision-2/internal/video"
	"github.com/scribe-vision-2/internal/web"
)

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s != "" {
			return s
		}
	}
	return ""
}

func sanitizeBearerKey(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "Bearer ")
	return strings.TrimSpace(s)
}

// loadDotEnv loads simple KEY=VALUE pairs from a .env file.
// It only sets variables that are not already present in the process env.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" {
			continue
		}
		if _, exists := os.LookupEnv(k); exists {
			continue
		}
		// strip optional quotes
		if len(v) >= 2 {
			if (v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"') {
				v = v[1 : len(v)-1]
			}
		}
		_ = os.Setenv(k, v)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

func main() {
	configPath := flag.String("config", "configs/config.yaml", "config file path")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	// 开发体验：如果项目根目录存在 .env，则自动加载（不覆盖已有环境变量）
	if wd, err := os.Getwd(); err == nil {
		dotenv := filepath.Join(wd, ".env")
		if _, err := os.Stat(dotenv); err == nil {
			if err := loadDotEnv(dotenv); err != nil {
				slog.Warn("load .env failed", "err", err)
			}
		}
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Warn("config load failed, using defaults", "err", err)
		cfg = &config.Config{
			Server: config.ServerConfig{Port: 8080, Host: "0.0.0.0"},
			LLM:    config.LLMConfig{Provider: "minimax", BaseURL: "https://api.minimax.chat/v1", Model: "MiniMax-Text-01"},
			Data:   config.DataConfig{DBPath: "data/scribe.db", DataDir: "data"},
		}
	}

	// 兼容：如果配置里没带 key，则尝试从常见环境变量读取
	cfg.LLM.APIKey = firstNonEmpty(
		cfg.LLM.APIKey,
		os.Getenv("LLM_API_KEY"),
		os.Getenv("OPENAI_API_KEY"),
		os.Getenv("MINIMAX_API_KEY"),
	)
	cfg.LLM.APIKey = sanitizeBearerKey(cfg.LLM.APIKey)
	if cfg.LLM.APIKey == "" {
		slog.Warn("LLM API key is empty; storyboard generation will fail", "hint", "set llm.api_key in configs/config.yaml or export LLM_API_KEY")
	}

	// 兼容：允许通过环境变量覆盖模型名（不同账号/套餐可用模型不同）
	// 优先级：环境变量 > 配置文件
	cfg.LLM.Model = firstNonEmpty(
		os.Getenv("LLM_MODEL"),
		os.Getenv("MINIMAX_MODEL"),
		os.Getenv("OPENAI_MODEL"),
		cfg.LLM.Model,
	)
	cfg.LLM.Model = strings.TrimSpace(cfg.LLM.Model)

	for _, dir := range []string{"data", "data/novels", "data/images", "data/audio", "data/videos"} {
		os.MkdirAll(dir, 0o755)
	}

	db, err := store.Open(cfg.Data.DBPath)
	if err != nil {
		slog.Error("database init failed", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	slog.Info("database ready", "path", cfg.Data.DBPath)

	llmClient := llm.NewClient(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model)
	imgGen := imagery.NewMiniMaxImageGen(cfg.LLM.BaseURL, cfg.LLM.APIKey, "data/images")
	// 获取项目根目录 (用于定位 .venv)
	projectDir, _ := os.Getwd()
	ttsEngine := tts.NewEdgeTTS("data/audio", "", projectDir)
	composer := video.NewComposer(projectDir)
	dyClient := douyin.NewClient(cfg.Douyin.ClientKey, cfg.Douyin.ClientSecret, cfg.Douyin.RedirectURI)

	pipe := pipeline.New(db, llmClient, imgGen, ttsEngine, composer, dyClient)

	scrapers := map[string]scraper.Scraper{
		"fanqie": scraper.NewFanqieScraper(),
	}
	slog.Info("scrapers registered (browser launches on first use)")

	srv := web.NewServer(db, pipe, scrapers)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	httpSrv := &http.Server{
		Addr:         fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("server listening", "addr", httpSrv.Addr)
		fmt.Printf("\n  => http://localhost:%d\n\n", cfg.Server.Port)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("stopping gracefully...")
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpSrv.Shutdown(stopCtx)
	slog.Info("bye")
}
