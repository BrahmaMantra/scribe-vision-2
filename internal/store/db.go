package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type DB struct {
	*sql.DB
}

func Open(dbPath string) (*DB, error) {
	db, err := sql.Open("sqlite3", dbPath+"?_journal=WAL&_timeout=5000&_fk=1")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if err := migrate(db); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &DB{db}, nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
	CREATE TABLE IF NOT EXISTS novels (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		title       TEXT NOT NULL DEFAULT '',
		author      TEXT DEFAULT '',
		source_url  TEXT NOT NULL,
		platform    TEXT NOT NULL,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS chapters (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		novel_id    INTEGER NOT NULL REFERENCES novels(id),
		idx         INTEGER NOT NULL,
		title       TEXT NOT NULL,
		content     TEXT DEFAULT '',
		word_count  INTEGER DEFAULT 0,
		source_url  TEXT DEFAULT '',
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_chapters_novel ON chapters(novel_id, idx);

	CREATE TABLE IF NOT EXISTS storyboards (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		chapter_id  INTEGER NOT NULL REFERENCES chapters(id),
		data_json   TEXT NOT NULL,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS tasks (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		novel_id    INTEGER NOT NULL REFERENCES novels(id),
		chapter_id  INTEGER NOT NULL REFERENCES chapters(id),
		status      TEXT NOT NULL DEFAULT 'pending',
		progress    INTEGER DEFAULT 0,
		error_msg   TEXT DEFAULT '',
		video_path  TEXT DEFAULT '',
		douyin_url  TEXT DEFAULT '',
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);

	CREATE TABLE IF NOT EXISTS characters (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		novel_id    INTEGER NOT NULL REFERENCES novels(id),
		name        TEXT NOT NULL,
		appearance  TEXT NOT NULL,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(novel_id, name)
	);

	CREATE TABLE IF NOT EXISTS settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	`)
	return err
}

// ── Novel CRUD ──────────────────────────────────────────

type Novel struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	SourceURL string    `json:"source_url"`
	Platform  string    `json:"platform"`
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) InsertNovel(n *Novel) error {
	res, err := d.Exec(
		"INSERT INTO novels (title, author, source_url, platform) VALUES (?, ?, ?, ?)",
		n.Title, n.Author, n.SourceURL, n.Platform,
	)
	if err != nil {
		return err
	}
	n.ID, _ = res.LastInsertId()
	return nil
}

func (d *DB) GetNovel(id int64) (*Novel, error) {
	n := &Novel{}
	err := d.QueryRow("SELECT id, title, author, source_url, platform, created_at FROM novels WHERE id=?", id).
		Scan(&n.ID, &n.Title, &n.Author, &n.SourceURL, &n.Platform, &n.CreatedAt)
	if err != nil {
		return nil, err
	}
	return n, nil
}

func (d *DB) ListNovels() ([]Novel, error) {
	rows, err := d.Query("SELECT id, title, author, source_url, platform, created_at FROM novels ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var novels []Novel
	for rows.Next() {
		var n Novel
		if err := rows.Scan(&n.ID, &n.Title, &n.Author, &n.SourceURL, &n.Platform, &n.CreatedAt); err != nil {
			return nil, err
		}
		novels = append(novels, n)
	}
	return novels, nil
}

// ── Chapter CRUD ────────────────────────────────────────

type Chapter struct {
	ID        int64  `json:"id"`
	NovelID   int64  `json:"novel_id"`
	Index     int    `json:"index"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	WordCount int    `json:"word_count"`
	SourceURL string `json:"source_url"`
}

func (d *DB) InsertChapter(c *Chapter) error {
	c.WordCount = len([]rune(c.Content))
	res, err := d.Exec(
		"INSERT INTO chapters (novel_id, idx, title, content, word_count, source_url) VALUES (?, ?, ?, ?, ?, ?)",
		c.NovelID, c.Index, c.Title, c.Content, c.WordCount, c.SourceURL,
	)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

func (d *DB) ListChapters(novelID int64) ([]Chapter, error) {
	rows, err := d.Query(
		"SELECT id, novel_id, idx, title, word_count, source_url FROM chapters WHERE novel_id=? ORDER BY idx",
		novelID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chapters []Chapter
	for rows.Next() {
		var c Chapter
		if err := rows.Scan(&c.ID, &c.NovelID, &c.Index, &c.Title, &c.WordCount, &c.SourceURL); err != nil {
			return nil, err
		}
		chapters = append(chapters, c)
	}
	return chapters, nil
}

func (d *DB) GetChapterWithContent(id int64) (*Chapter, error) {
	c := &Chapter{}
	err := d.QueryRow(
		"SELECT id, novel_id, idx, title, content, word_count, source_url FROM chapters WHERE id=?", id,
	).Scan(&c.ID, &c.NovelID, &c.Index, &c.Title, &c.Content, &c.WordCount, &c.SourceURL)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ── Task CRUD ───────────────────────────────────────────

type Task struct {
	ID        int64  `json:"id"`
	NovelID   int64  `json:"novel_id"`
	ChapterID int64  `json:"chapter_id"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
	ErrorMsg  string `json:"error_msg,omitempty"`
	VideoPath string `json:"video_path,omitempty"`
	DouyinURL string `json:"douyin_url,omitempty"`
}

func (d *DB) InsertTask(t *Task) error {
	res, err := d.Exec(
		"INSERT INTO tasks (novel_id, chapter_id, status) VALUES (?, ?, ?)",
		t.NovelID, t.ChapterID, "pending",
	)
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	t.Status = "pending"
	return nil
}

func (d *DB) UpdateTask(t *Task) error {
	_, err := d.Exec(
		"UPDATE tasks SET status=?, progress=?, error_msg=?, video_path=?, douyin_url=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
		t.Status, t.Progress, t.ErrorMsg, t.VideoPath, t.DouyinURL, t.ID,
	)
	return err
}

func (d *DB) GetTask(id int64) (*Task, error) {
	t := &Task{}
	err := d.QueryRow(
		"SELECT id, novel_id, chapter_id, status, progress, error_msg, video_path, douyin_url FROM tasks WHERE id=?", id,
	).Scan(&t.ID, &t.NovelID, &t.ChapterID, &t.Status, &t.Progress, &t.ErrorMsg, &t.VideoPath, &t.DouyinURL)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (d *DB) ListTasks(novelID int64) ([]Task, error) {
	rows, err := d.Query(
		"SELECT id, novel_id, chapter_id, status, progress, error_msg, video_path, douyin_url FROM tasks WHERE novel_id=? ORDER BY id DESC",
		novelID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.NovelID, &t.ChapterID, &t.Status, &t.Progress, &t.ErrorMsg, &t.VideoPath, &t.DouyinURL); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, nil
}
