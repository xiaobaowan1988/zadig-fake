package server

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

// CodeHost 是代码源（GitHub / GitLab / Gitee / Gitea / 通用 git）。构建里的仓库用 codehost_name（= alias）引用它。
type CodeHost struct {
	ID          string `json:"id"`
	Type        string `json:"type"` // github | gitlab | gitee | gitea | other
	Alias       string `json:"alias"`
	Address     string `json:"address"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
}

func (c CodeHost) public() CodeHost { c.Password, c.AccessToken = "", ""; return c }

func (s *Server) codehostByAlias(alias string) (*CodeHost, error) {
	hs, err := store.List[CodeHost](s.DB, "codehost", "", false, 0, 0)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	for i := range hs {
		if hs[i].Alias == alias {
			return &hs[i], nil
		}
	}
	return nil, fmt.Errorf("code host %q not found", alias)
}

// resolveRepos 把 codehost_name + 仓库名换成 git 地址，并算出认证头（通过环境变量传给 Pod，不出现在脚本里）。
func (s *Server) resolveRepos(repos []RepoInput) error {
	for i := range repos {
		r := &repos[i]
		if r.CodeHostName == "" {
			if r.Address == "" {
				return fmt.Errorf("repo %q has neither a code host nor an address", r.RepoName)
			}
			continue
		}
		h, err := s.codehostByAlias(r.CodeHostName)
		if err != nil {
			return err
		}
		r.HostType = h.Type
		if r.Address == "" {
			r.Address = strings.TrimSuffix(h.Address, "/") + "/" + strings.Trim(r.RepoNamespace, "/") + "/" + r.RepoName + ".git"
		}
		switch {
		case h.AccessToken != "":
			user := "oauth2"
			if h.Type == "github" {
				user = "x-access-token"
			}
			r.Auth = base64.StdEncoding.EncodeToString([]byte(user + ":" + h.AccessToken))
		case h.Username != "":
			r.Auth = base64.StdEncoding.EncodeToString([]byte(h.Username + ":" + h.Password))
		}
	}
	return nil
}

// prRef 是各家代码托管平台上 PR / MR 的 ref。
func prRef(hostType string, n int) string {
	if hostType == "gitlab" {
		return fmt.Sprintf("merge-requests/%d/head", n)
	}
	return fmt.Sprintf("pull/%d/head", n)
}

func (s *Server) routesCodeHosts(r *httpx.Router) {
	for _, base := range []string{"/openapi/codehosts", "/api/v1/codehosts"} {
		r.GET(base, func(c *httpx.Ctx) error {
			hs, err := store.List[CodeHost](s.DB, "codehost", "", false, 0, 0)
			if err != nil {
				return httpx.Internal(err)
			}
			out := []CodeHost{}
			for _, h := range hs {
				out = append(out, h.public())
			}
			return c.OK(out)
		})
		r.POST(base, func(c *httpx.Ctx) error {
			var h CodeHost
			if err := c.Bind(&h); err != nil {
				return err
			}
			if h.Alias == "" || h.Address == "" {
				return httpx.BadRequest("alias and address are required")
			}
			if h.Type == "" {
				h.Type = "other"
			}
			if _, err := s.codehostByAlias(h.Alias); err == nil {
				return httpx.Conflict("code host %q already exists", h.Alias)
			}
			n, _ := s.DB.Next("codehost")
			h.ID = fmt.Sprint(n)
			if err := s.DB.Put("codehost", h.ID, "", n, h); err != nil {
				return httpx.Internal(err)
			}
			return c.OK(h.public())
		})
		r.DELETE(base+"/:id", func(c *httpx.Ctx) error {
			if err := s.DB.Delete("codehost", c.Param("id")); err != nil {
				return httpx.Internal(err)
			}
			return c.Success()
		})
	}
}
