package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/scribe-vision-2/internal/douyin"
	"github.com/scribe-vision-2/internal/imagery"
	"github.com/scribe-vision-2/internal/llm"
	"github.com/scribe-vision-2/internal/store"
	"github.com/scribe-vision-2/internal/tts"
	"github.com/scribe-vision-2/internal/video"
)

// Pipeline 核心编排引擎
type Pipeline struct {
	db        *store.DB
	llm       *llm.Client
	imagery   imagery.Generator
	tts       tts.Engine
	composer  *video.Composer
	publisher *douyin.Client

	mu         sync.RWMutex
	progress   map[int64]*ProgressInfo // taskID → progress
}

type ProgressInfo struct {
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Message  string `json:"message"`
}

func New(
	db *store.DB,
	llmClient *llm.Client,
	imgGen imagery.Generator,
	ttsEngine tts.Engine,
	composer *video.Composer,
	publisher *douyin.Client,
) *Pipeline {
	return &Pipeline{
		db:       db,
		llm:      llmClient,
		imagery:  imgGen,
		tts:      ttsEngine,
		composer:  composer,
		publisher: publisher,
		progress:  make(map[int64]*ProgressInfo),
	}
}

func (p *Pipeline) GetProgress(taskID int64) *ProgressInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.progress[taskID]
}

func (p *Pipeline) setProgress(taskID int64, status string, progress int, msg string) {
	p.mu.Lock()
	p.progress[taskID] = &ProgressInfo{Status: status, Progress: progress, Message: msg}
	p.mu.Unlock()

	// 同步更新数据库
	errMsg := ""
	if status == "error" {
		errMsg = msg
	}
	p.db.UpdateTask(&store.Task{
		ID:       taskID,
		Status:   status,
		Progress: progress,
		ErrorMsg: errMsg,
	})
}

// RunChapter 执行单章的完整 pipeline
func (p *Pipeline) RunChapter(ctx context.Context, taskID, chapterID int64) error {
	log := slog.With("task_id", taskID, "chapter_id", chapterID)

	// 获取章节
	chapter, err := p.db.GetChapterWithContent(chapterID)
	if err != nil {
		return fmt.Errorf("get chapter: %w", err)
	}

	if chapter.Content == "" {
		return fmt.Errorf("chapter %d has no content", chapterID)
	}

	// ── Step 1: LLM 分镜 ──
	p.setProgress(taskID, "summarizing", 10, "AI 正在生成分镜脚本...")
	log.Info("generating storyboard")

	storyboard, err := p.llm.GenerateStoryboard(ctx, chapter.Title, chapter.Content)
	if err != nil {
		p.setProgress(taskID, "error", 10, "分镜生成失败: "+err.Error())
		return fmt.Errorf("storyboard: %w", err)
	}
	log.Info("storyboard ready", "scenes", len(storyboard.Scenes))
	p.setProgress(taskID, "summarizing", 25, fmt.Sprintf("分镜完成: %d 个场景", len(storyboard.Scenes)))

	// ── Step 2: 并发生图 + TTS ──
	sceneAssets := make([]video.SceneAsset, len(storyboard.Scenes))

	for i, scene := range storyboard.Scenes {
		log.Info("processing scene", "scene_id", scene.SceneID, "of", len(storyboard.Scenes))
		p.setProgress(taskID, "generating", 25+i*45/len(storyboard.Scenes),
			fmt.Sprintf("场景 %d/%d: 生成图片+语音...", i+1, len(storyboard.Scenes)))

		// 生图
		imgPath, err := p.imagery.Generate(ctx, scene.ImagePrompt, "anime")
		if err != nil {
			p.setProgress(taskID, "error", 0, fmt.Sprintf("场景%d生图失败: %s", i+1, err))
			return fmt.Errorf("image scene %d: %w", i, err)
		}

		// TTS
		audioPath, err := p.tts.Synthesize(ctx, scene.Narration, scene.Emotion)
		if err != nil {
			p.setProgress(taskID, "error", 0, fmt.Sprintf("场景%d语音失败: %s", i+1, err))
			return fmt.Errorf("tts scene %d: %w", i, err)
		}

		sceneAssets[i] = video.SceneAsset{
			ImagePath:   imgPath,
			AudioPath:   audioPath,
			Subtitle:    scene.Narration,
			DurationSec: float64(scene.DurationSec),
			Effect:      "ken_burns",
		}
	}

	// ── Step 3: 合成视频 ──
	p.setProgress(taskID, "composing", 75, "正在合成视频...")
	log.Info("composing video")

	videoPath := fmt.Sprintf("data/videos/task_%d.mp4", taskID)
	finalPath, err := p.composer.Compose(ctx, video.ComposeParams{
		Scenes:     sceneAssets,
		OutputPath: videoPath,
		Width:      1080,
		Height:     1920,
		FPS:        30,
	})
	if err != nil {
		p.setProgress(taskID, "error", 75, "视频合成失败: "+err.Error())
		return fmt.Errorf("compose: %w", err)
	}

	// 更新任务视频路径
	p.db.UpdateTask(&store.Task{
		ID:        taskID,
		Status:    "composed",
		Progress:  90,
		VideoPath: finalPath,
	})

	// ── Step 4: 发布到抖音 (可选) ──
	if p.publisher != nil && p.publisher.AccessToken != "" {
		p.setProgress(taskID, "publishing", 92, "正在发布到抖音...")
		log.Info("publishing to douyin")

		err := p.publisher.UploadAndPublish(ctx, finalPath, storyboard.Title, []string{"小说", "推荐", "必看"})
		if err != nil {
			log.Warn("publish failed", "err", err)
			p.setProgress(taskID, "done", 100, "视频已生成，发布失败: "+err.Error())
		} else {
			p.setProgress(taskID, "done", 100, "视频已生成并发布!")
		}
	} else {
		p.setProgress(taskID, "done", 100, "视频已生成: "+finalPath)
	}

	log.Info("pipeline complete", "video", finalPath)
	return nil
}
