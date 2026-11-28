// Package blob 抽象对象存储：流水线日志和构建缓存。生产用 S3 兼容存储（MinIO），没配置时日志落本地目录。
package blob

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Config struct {
	Endpoint, AccessKey, SecretKey, Bucket string
	Secure                                 bool
	LocalDir                               string // 没配 Endpoint 时使用
}

type Store struct {
	cfg Config
	mc  *minio.Client
}

func New(cfg Config) (*Store, error) {
	s := &Store{cfg: cfg}
	if cfg.Endpoint == "" {
		return s, os.MkdirAll(cfg.LocalDir, 0o755)
	}
	mc, err := minio.New(cfg.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""), Secure: cfg.Secure})
	if err != nil {
		return nil, err
	}
	s.mc = mc
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ok, err := mc.BucketExists(ctx, cfg.Bucket)
	if err != nil {
		return nil, fmt.Errorf("check bucket: %w", err)
	}
	if !ok {
		if err := mc.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{}); err != nil {
			return nil, fmt.Errorf("make bucket: %w", err)
		}
	}
	return s, nil
}

// HasS3 表示是否有可预签名的 S3（构建缓存只在有 S3 时可用）。
func (s *Store) HasS3() bool { return s.mc != nil }

func (s *Store) Put(ctx context.Context, key string, data []byte) error {
	if s.mc == nil {
		p := filepath.Join(s.cfg.LocalDir, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	}
	_, err := s.mc.PutObject(ctx, s.cfg.Bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "text/plain"})
	return err
}

// Get 读取对象；不存在返回 (nil, false, nil)。
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if s.mc == nil {
		b, err := os.ReadFile(filepath.Join(s.cfg.LocalDir, filepath.FromSlash(key)))
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return b, err == nil, err
	}
	o, err := s.mc.GetObject(ctx, s.cfg.Bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, false, err
	}
	defer o.Close()
	b, err := io.ReadAll(o)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, false, nil
		}
		return nil, false, err
	}
	return b, true, nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if s.mc == nil {
		_, err := os.Stat(filepath.Join(s.cfg.LocalDir, filepath.FromSlash(key)))
		return err == nil, nil
	}
	_, err := s.mc.StatObject(ctx, s.cfg.Bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// PresignGet / PresignPut 生成给 Pod 用的临时 URL，Pod 里只需要 curl，不需要任何 S3 凭据。
// publicEndpoint 是 Pod 能访问到的 S3 地址（和 aslan 自己访问的地址可能不同），为空则用 Endpoint。
func (s *Store) PresignGet(ctx context.Context, key, publicEndpoint string, ttl time.Duration) (string, error) {
	return s.presign(ctx, "GET", key, publicEndpoint, ttl)
}
func (s *Store) PresignPut(ctx context.Context, key, publicEndpoint string, ttl time.Duration) (string, error) {
	return s.presign(ctx, "PUT", key, publicEndpoint, ttl)
}

func (s *Store) presign(ctx context.Context, method, key, publicEndpoint string, ttl time.Duration) (string, error) {
	if s.mc == nil {
		return "", fmt.Errorf("object storage is not configured")
	}
	var u *url.URL
	var err error
	if method == "GET" {
		u, err = s.mc.PresignedGetObject(ctx, s.cfg.Bucket, key, ttl, nil)
	} else {
		u, err = s.mc.PresignedPutObject(ctx, s.cfg.Bucket, key, ttl)
	}
	if err != nil {
		return "", err
	}
	if publicEndpoint != "" && publicEndpoint != s.cfg.Endpoint {
		// 签名里包含 Host，换地址后签名会失效，所以这里要用 Pod 能访问的地址重新创建客户端来签
		pc, err := minio.New(strings.TrimPrefix(strings.TrimPrefix(publicEndpoint, "http://"), "https://"), &minio.Options{Creds: credentials.NewStaticV4(s.cfg.AccessKey, s.cfg.SecretKey, ""), Secure: s.cfg.Secure, Region: "us-east-1"})
		if err != nil {
			return "", err
		}
		if method == "GET" {
			u, err = pc.PresignedGetObject(ctx, s.cfg.Bucket, key, ttl, nil)
		} else {
			u, err = pc.PresignedPutObject(ctx, s.cfg.Bucket, key, ttl)
		}
		if err != nil {
			return "", err
		}
	}
	return u.String(), nil
}
