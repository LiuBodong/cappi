package main

import "testing"

func TestEffectiveVersion(t *testing.T) {
	cases := []struct {
		name   string
		inject string
		mod    string
		want   string
	}{
		{"ldflags 优先于 build info", "0.4.0", "v0.3.0", "0.4.0"},
		{"ldflags 去 v 前缀", "v0.4.0", "(devel)", "0.4.0"},
		{"go install 走 build info", "dev", "v0.4.0", "0.4.0"},
		{"go build 本地构建保留 dev", "dev", "(devel)", "dev"},
		{"本地 go run 保留 dev", "dev", "", "dev"},
		{"空注入回退 build info", "", "v1.2.3", "1.2.3"},
		{"全空兜底 dev", "", "", "dev"},
		{"本地 VCS 伪版本回退 dev", "dev", "v0.0.0-20261221095303-59659c1147ab+dirty", "dev"},
		{"带基准版本的伪版本回退 dev", "dev", "v0.4.1-0.20261221095303-59659c1147ab", "dev"},
		{"预发布 tag 版本可用", "dev", "v0.4.0-rc.1", "0.4.0-rc.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveVersion(tc.inject, tc.mod); got != tc.want {
				t.Fatalf("effectiveVersion(%q, %q) = %q, want %q", tc.inject, tc.mod, got, tc.want)
			}
		})
	}
}
