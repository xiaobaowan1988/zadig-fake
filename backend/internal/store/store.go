// Package store 是一个基于 SQLite 的简单文档存储：每条记录是 (kind, id) 加一段 JSON。
// 项目、环境、工作流、任务等都按这个方式保存，按项目过滤和按序号排序即可满足全部查询。
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sync"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
	mu sync.Mutex // SQLite 单写，统一串行化最省心
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS docs (kind TEXT NOT NULL, id TEXT NOT NULL, project TEXT NOT NULL DEFAULT '', seq INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, PRIMARY KEY(kind, id))`,
		`CREATE INDEX IF NOT EXISTS docs_project ON docs(kind, project, seq)`,
		`CREATE TABLE IF NOT EXISTS counters (name TEXT PRIMARY KEY, n INTEGER NOT NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			return nil, err
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Put 写入或覆盖一条记录。
func (s *Store) Put(kind, id, project string, seq int64, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO docs(kind,id,project,seq,data) VALUES(?,?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET project=excluded.project, seq=excluded.seq, data=excluded.data`, kind, id, project, seq, string(b))
	return err
}

// Get 读取一条记录，不存在返回 (false, nil)。
func (s *Store) Get(kind, id string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var data string
	err := s.db.QueryRow(`SELECT data FROM docs WHERE kind=? AND id=?`, kind, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(data), out)
}

func (s *Store) Delete(kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM docs WHERE kind=? AND id=?`, kind, id)
	return err
}

// DeleteWhere 删除某个 kind 下 id 以 prefix 开头的所有记录。
func (s *Store) DeletePrefix(kind, prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM docs WHERE kind=? AND substr(id,1,?)=?`, kind, len(prefix), prefix)
	return err
}

func (s *Store) listRaw(q string, args ...any) ([][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, []byte(d))
	}
	return out, rows.Err()
}

// List 返回某个 kind 下的记录；project 为空表示不过滤；按 seq 升序（desc=true 则降序），同 seq 按 id。
func List[T any](s *Store, kind, project string, desc bool, limit, offset int) ([]T, error) {
	q := `SELECT data FROM docs WHERE kind=?`
	args := []any{kind}
	if project != "" {
		q += ` AND project=?`
		args = append(args, project)
	}
	if desc {
		q += ` ORDER BY seq DESC, id DESC`
	} else {
		q += ` ORDER BY seq ASC, id ASC`
	}
	if limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	raws, err := s.listRaw(q, args...)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(raws))
	for _, r := range raws {
		var v T
		if err := json.Unmarshal(r, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ListPrefix 返回 id 以 prefix 开头的记录（用来取“某个环境下的所有服务”这类从属关系）。
func ListPrefix[T any](s *Store, kind, prefix string) ([]T, error) {
	raws, err := s.listRaw(`SELECT data FROM docs WHERE kind=? AND substr(id,1,?)=? ORDER BY seq ASC, id ASC`, kind, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(raws))
	for _, r := range raws {
		var v T
		if err := json.Unmarshal(r, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Store) Count(kind, project string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	q, args := `SELECT COUNT(*) FROM docs WHERE kind=?`, []any{kind}
	if project != "" {
		q += ` AND project=?`
		args = append(args, project)
	}
	return n, s.db.QueryRow(q, args...).Scan(&n)
}

// Next 返回名为 name 的计数器的下一个值（从 1 开始），用于任务序号等。
func (s *Store) Next(name string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int64
	err = tx.QueryRow(`SELECT n FROM counters WHERE name=?`, name).Scan(&n)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	n++
	if _, err := tx.Exec(`INSERT INTO counters(name,n) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET n=excluded.n`, name, n); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
