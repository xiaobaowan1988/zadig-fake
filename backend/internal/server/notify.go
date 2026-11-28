package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// execNotification 发 webhook 通知：企业微信 / 钉钉 / 飞书群机器人，或者通用 webhook。
func (s *Server) execNotification(ctx context.Context, tc *TaskCtx, job map[string]any, logf logFn) (map[string]any, error) {
	sp := jspec(job)
	title, content := tc.subst(jstr(sp, "title")), tc.subst(jstr(sp, "content"))
	pick := func(key string) map[string]any { m, _ := sp[key].(map[string]any); return m }
	var url, token string
	var payload any
	switch jstr(sp, "webhook_type") {
	case "wechat":
		c := pick("wechat_notification_config")
		url = jstr(c, "hook_address")
		payload = map[string]any{"msgtype": "markdown", "markdown": map[string]any{"content": "### " + title + "\n" + content}}
	case "dingding":
		c := pick("dingding_notification_config")
		url = jstr(c, "hook_address")
		payload = map[string]any{"msgtype": "markdown", "markdown": map[string]any{"title": title, "text": "### " + title + "\n" + content}}
	case "feishu_hook", "lark_hook":
		c := pick("lark_hook_notification_config")
		url = jstr(c, "hook_address")
		payload = map[string]any{"msg_type": "text", "content": map[string]any{"text": title + "\n" + content}}
	case "webhook":
		c := pick("webhook_notification_config")
		url, token = jstr(c, "address"), jstr(c, "token")
		payload = map[string]any{"title": title, "content": content, "project": tc.Project, "workflow": tc.WfKey, "task_id": tc.TaskID}
	default:
		return nil, fmt.Errorf("notification type %q is not supported (supported: wechat, dingding, feishu_hook, webhook)", jstr(sp, "webhook_type"))
	}
	if url == "" {
		return nil, fmt.Errorf("notification address is empty")
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("send notification: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("notification endpoint returned %d: %s", resp.StatusCode, b)
	}
	logf("Notification sent (%s), response %d.", jstr(sp, "webhook_type"), resp.StatusCode)
	return map[string]any{}, nil
}
